//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// gcStartupDelay lets a daemon that just replaced another one settle first.
	gcStartupDelay = 5 * time.Minute
	// gcTick is how often the loop looks at the disk and the clock.
	gcTick = time.Minute
	// gcLowDiskRetry spaces the collections of a disk that stays low, since what one left behind the next one mostly leaves too.
	gcLowDiskRetry = 30 * time.Minute
	// gcUpkeepInterval is how often old daemon builds and build caches are looked at. A busy host installs a build with every merge and fills a cache with tens of gigabytes an hour, which gc.interval_hours is too long for.
	gcUpkeepInterval = 30 * time.Minute
	// gcLowDiskUpkeep replaces it while a disk is low: builds that run fill the space that a collection freed within half an hour.
	gcLowDiskUpkeep = 10 * time.Minute
	// gcFullDisk is what a disk has left when builds are about to fail for want of space. Only then do caches give up entries that a running build may still read.
	gcFullDisk = 3 << 30
	// gcCapTick is how often a pause between builds is looked for in which a cache can be cut down to its limit.
	gcCapTick = 5 * time.Second
	// gcCapBuildingInterval replaces it while a build runs, when only the entries older than gc.CacheGrace can go.
	gcCapBuildingInterval = 5 * time.Minute
)

var errGCRunning = errors.New("a garbage collection is already in progress")

// collector is the daemon's garbage collection (Daemon.StartGC). Its record is in gc.json of the home.
//
// Note: what may go, and what never does, is in .agents/notes/implemented/feature/2026-12-26-garbage-collection.md.
type collector struct {
	path string
	// stopped ends with the daemon, and a collection with it.
	stopped context.Context
	stop    context.CancelFunc

	mu      sync.Mutex
	running bool
	// started is when StartGC began, zero when nothing collects by itself.
	started time.Time
	record  gcRecord
	// caches are the build caches of the last collection, whose disks can be others than that of the home.
	caches []string
}

type gcRecord struct {
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	// UpkeepAt is when daemon builds and caches were last collected, by whichever collection, and Version the daemon that did it.
	UpkeepAt        *time.Time          `json:"upkeepAt,omitempty"`
	Version         string              `json:"version,omitempty"`
	Errors          []string            `json:"errors,omitempty"`
	LastFreed       *protocol.GCSummary `json:"lastFreed,omitempty"`
	TotalFreedBytes int64               `json:"totalFreedBytes"`
	// Merged are the worktrees of merged pull requests that are still there, by workspace.
	Merged map[string]mergedKept `json:"merged,omitempty"`
}

func newCollector(home string) *collector {
	g := &collector{path: filepath.Join(home, "gc.json")}
	g.stopped, g.stop = context.WithCancel(context.Background())
	// Without a readable record the counts start again.
	if data, err := os.ReadFile(g.path); err == nil && json.Unmarshal(data, &g.record) != nil {
		g.record = gcRecord{}
	}
	return g
}

// lastFreed is the last collection that freed space, nil when there was none or the daemon has no collector.
func (g *collector) lastFreed() *protocol.GCSummary {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.record.LastFreed
}

func (d *Daemon) gcStatus() protocol.GCStatus {
	g := d.gc
	cfg := d.cfgMgr.Config().GC
	if g == nil {
		return protocol.GCStatus{Auto: cfg.Auto}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := protocol.GCStatus{Auto: cfg.Auto, Running: g.running, LastRunAt: g.record.LastRunAt, Errors: g.record.Errors, LastFreed: g.record.LastFreed, TotalFreedBytes: g.record.TotalFreedBytes}
	if cfg.Auto && !g.started.IsZero() {
		next := g.dueLocked(cfg)
		if upkeep := g.upkeepDueLocked(); upkeep.Before(next) {
			next = upkeep
		}
		next = next.UTC()
		st.NextRunAt = &next
	}
	for _, k := range g.record.Merged {
		st.MergedKept = append(st.MergedKept, k.GCKept)
	}
	slices.SortFunc(st.MergedKept, func(a, b protocol.GCKept) int { return cmp.Compare(a.Path, b.Path) })
	return st
}

// StartGC collects by itself until ctx or the daemon ends: every gc.interval_hours, and at once when a disk has less left than gc.low_disk_gb or what placement needs (gcConfig). In between, after a new version took over and when builds have ended that filled a cache, it only looks at daemon builds and caches. The process that serves a home calls it; a daemon that is only started, as in tests, leaves the caches of the computer alone.
func (d *Daemon) StartGC(ctx context.Context) {
	started := time.Now()
	d.gc.mu.Lock()
	d.gc.started = started
	d.gc.mu.Unlock()
	go func() {
		var w cacheWatch
		tick := time.NewTicker(gcCapTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-d.gc.stopped.Done():
				return
			case now := <-tick.C:
				if err := d.capCaches(ctx, &w, now); err != nil && ctx.Err() == nil && !errors.Is(err, errGCRunning) {
					d.logger().Warn("cut down build caches", "err", err)
				}
			}
		}
	}()
	go func() {
		var lastLow, lastMerged, last time.Time
		tick := time.NewTicker(gcTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-d.gc.stopped.Done():
				return
			case <-tick.C:
			}
			now, cfg := time.Now(), d.gcConfig()
			// A low disk does not wait for the daemon to settle.
			if now.Sub(started) < gcStartupDelay && !d.gcDiskLow(cfg) {
				continue
			}
			if now.Sub(lastMerged) >= mergedRetry && !d.isSevereCPUMemPressure() {
				lastMerged = now
				d.retryMergedWorktrees(ctx)
			}
			if !cfg.Auto {
				continue
			}
			low := d.gcDiskLow(cfg)
			trigger := d.gc.trigger(cfg, now, last, lastLow, low)
			if trigger == "" {
				continue
			}
			if !low && d.isSevereCPUMemPressure() {
				continue
			}
			last = now
			if trigger == protocol.GCTriggerLowDisk {
				lastLow = now
			}
			if _, err := d.collectGarbage(ctx, trigger, false); err != nil && ctx.Err() == nil && !errors.Is(err, errGCRunning) {
				d.logger().Warn("garbage collection", "trigger", trigger, "err", err)
			}
		}
	}()
}

// trigger says which collection to start now, "" for none. last is when this process started the last one, and lastLow the last one for a low disk.
func (g *collector) trigger(cfg protocol.GCConfig, now, last, lastLow time.Time, low bool) string {
	switch {
	case low && now.Sub(lastLow) >= gcLowDiskRetry:
		return protocol.GCTriggerLowDisk
	case !now.Before(g.due(cfg)):
		return protocol.GCTriggerScheduled
	case !now.Before(g.upkeepDue()), low && now.Sub(last) >= gcLowDiskUpkeep:
		return protocol.GCTriggerUpkeep
	}
	return ""
}

// due is when the next scheduled collection is: an interval after the last one, also when the daemon restarted since.
func (g *collector) due(cfg protocol.GCConfig) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dueLocked(cfg)
}

func (g *collector) dueLocked(cfg protocol.GCConfig) time.Time {
	next, interval := g.started.Add(gcStartupDelay), time.Duration(cfg.IntervalHours)*time.Hour
	if last := g.record.LastRunAt; last != nil && last.Add(interval).After(next) && !last.After(time.Now()) {
		next = last.Add(interval)
	}
	return next
}

// upkeepDue is when daemon builds and caches are looked at next.
func (g *collector) upkeepDue() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.upkeepDueLocked()
}

func (g *collector) upkeepDueLocked() time.Time {
	next := g.started.Add(gcStartupDelay)
	// A new version leaves the build before the previous one behind, so it does not wait.
	if last := g.record.UpkeepAt; last != nil && g.record.Version == Version && last.Add(gcUpkeepInterval).After(next) && !last.After(time.Now()) {
		next = last.Add(gcUpkeepInterval)
	}
	return next
}

// cacheShare is the part of its disk that a build cache may take at most, whatever gc.build_cache_max_gb says: 20 GB are half of a small disk.
const cacheShare = 4

// cacheLimit is the size that a build cache is cut down to on a disk with total bytes, 0 when that is unknown.
func cacheLimit(maxGB float64, total uint64) int64 {
	limit := int64(maxGB * (1 << 30))
	if total > 0 {
		limit = min(limit, int64(total/cacheShare))
	}
	return limit
}

// gcDiskTotal is the size of the disk that holds dir, 0 when it is unknown.
func (d *Daemon) gcDiskTotal(dir string) uint64 {
	if d.opts.GCDiskFree != nil {
		return 0
	}
	_, total, _ := resources.DiskUsage(dir)
	return total
}

// gcConfig is the gc section of the config, with a low disk that begins no lower than where placement takes the host back. Below that a host with a large min_free_disk_gb would get no work and free nothing either.
func (d *Daemon) gcConfig() protocol.GCConfig {
	cfg := d.cfgMgr.Config()
	gc, placed := cfg.GC, cfg.Placement
	if gc.LowDiskGB > 0 && !placed.Disabled && placed.Role != protocol.HostRoleControl {
		reserve := placed.Effective(0, 0).MinFreeDiskGB
		gc.LowDiskGB = max(gc.LowDiskGB, int(math.Ceil(float64(reserve)*protocol.PlacementReopenDisk)))
	}
	return gc
}

// gcLowAt reports whether the disk that holds dir is short of space.
func (d *Daemon) gcLowAt(cfg protocol.GCConfig, dir string) bool {
	free, ok := d.gcDiskFree(dir)
	return ok && free < uint64(cfg.LowDiskGB)<<30
}

func (d *Daemon) gcDiskFree(dir string) (uint64, bool) {
	if d.opts.GCDiskFree != nil {
		return d.opts.GCDiskFree(dir), true
	}
	free, _, err := resources.DiskUsage(dir)
	return free, err == nil
}

func (d *Daemon) gcBuildCaches(ctx context.Context) []string {
	if d.opts.GCBuildCaches != nil {
		return d.opts.GCBuildCaches
	}
	return buildCaches(ctx)
}

// isSevereCPUMemPressure reports whether the daemon currently observes severe CPU or memory pressure.
func (d *Daemon) isSevereCPUMemPressure() bool {
	if d.resources == nil {
		return false
	}
	p := d.resources.Pressure()
	return p != nil && p.Severity == protocol.PressureSevere && (p.Kind == protocol.PressureCPU || p.Kind == protocol.PressureMemory)
}

// gcDiskLow reports whether a disk with the home, the workspaces or the caches of this user is short of space. It is asked every minute, so it does not start Go to find a cache elsewhere.
func (d *Daemon) gcDiskLow(cfg protocol.GCConfig) bool {
	if cfg.LowDiskGB == 0 {
		return false
	}
	dirs := append([]string{d.cfgMgr.HomeDir()}, d.resourceWorkspaceDirs()...)
	if cache, err := os.UserCacheDir(); err == nil {
		dirs = append(dirs, cache)
	}
	d.gc.mu.Lock()
	dirs = append(dirs, d.gc.caches...)
	d.gc.mu.Unlock()
	for _, dir := range dirs {
		if d.gcLowAt(cfg, dir) {
			return true
		}
	}
	return false
}

// collectGarbage removes what nothing needs any more, or with dryRun only finds it. With protocol.GCTriggerUpkeep it leaves worktrees and temporary files alone, except that on a low disk what killed Go builds left goes before the build caches have to give anything. Each kind is collected on its own, so what fails for one is reported and the others go on.
func (d *Daemon) collectGarbage(ctx context.Context, trigger string, dryRun bool) (protocol.GCReport, error) {
	g := d.gc
	g.mu.Lock()
	if g.running {
		g.mu.Unlock()
		return protocol.GCReport{}, errGCRunning
	}
	g.running = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.running = false
		g.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(g.stopped, cancel)()

	cfg, home := d.gcConfig(), d.cfgMgr.HomeDir()
	rep := protocol.GCReport{Trigger: trigger, DryRun: dryRun, StartedAt: time.Now().UTC(), Items: []protocol.GCItem{}}
	rep.DiskFreeBefore, _ = d.gcDiskFree(home)
	add := func(items []protocol.GCItem, err error) {
		rep.Items = append(rep.Items, items...)
		for _, it := range items {
			rep.FreedBytes += it.Bytes
		}
		if err != nil {
			rep.Errors = append(rep.Errors, err.Error())
		}
	}
	upkeep := trigger == protocol.GCTriggerUpkeep
	if upkeep && !d.gcDiskLow(cfg) {
		cfg.TempHours = 0
	}
	add(collectFiles(ctx, home, cfg, upkeep, dryRun))
	if !upkeep && ctx.Err() == nil {
		items, kept, err := d.collectWorktrees(ctx, cfg.ArchivedWorktreeDays, dryRun)
		rep.Kept = kept
		add(items, err)
	}
	// The caches come last: on a low disk they only give what the rest did not.
	if cfg.BuildCacheMaxGB > 0 {
		caches := d.gcBuildCaches(ctx)
		g.mu.Lock()
		g.caches = caches
		g.mu.Unlock()
		for _, dir := range caches {
			if ctx.Err() != nil {
				break
			}
			var short int64
			var full bool
			if free, ok := d.gcDiskFree(dir); ok && cfg.LowDiskGB > 0 && free < uint64(cfg.LowDiskGB)<<30 {
				// Half as much again, so that the disk is not low again at once.
				short = int64(cfg.LowDiskGB)<<30*3/2 - int64(free)
				full = free < gcFullDisk
				if dryRun {
					short -= rep.FreedBytes
				}
			}
			add(collectCache(ctx, dir, cacheLimit(cfg.BuildCacheMaxGB, d.gcDiskTotal(dir)), short, func() (time.Time, bool) { return d.gcBuilding(ctx) }, dryRun, full))
		}
	}
	rep.DiskFree, _ = d.gcDiskFree(home)
	rep.FinishedAt = time.Now().UTC()
	complete := ctx.Err() == nil
	if !complete {
		rep.Errors = append(rep.Errors, "stopped before it was done")
	}
	if !dryRun {
		d.gcDone(rep, complete)
	}
	return rep, nil
}

func (g *collector) saveLocked() error {
	data, err := json.Marshal(g.record)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(g.path, data, 0o600)
}

// gcDone records a collection, logs it and reports freed space as an event. One that was not complete, because an update replaced the daemon meanwhile, stays due for the next daemon.
func (d *Daemon) gcDone(rep protocol.GCReport, complete bool) {
	g := d.gc
	g.mu.Lock()
	if complete {
		g.record.UpkeepAt, g.record.Version = &rep.FinishedAt, Version
		if rep.Trigger != protocol.GCTriggerUpkeep {
			g.record.LastRunAt, g.record.Errors = &rep.FinishedAt, rep.Errors
		} else if len(rep.Errors) > 0 {
			// Without any, those about what it does not look at stay.
			g.record.Errors = rep.Errors
		}
	}
	var freed *protocol.GCSummary
	if rep.FreedBytes > 0 {
		sum := rep.Summary()
		freed = &sum
		g.record.LastFreed = freed
		g.record.TotalFreedBytes += rep.FreedBytes
	}
	err := g.saveLocked()
	g.mu.Unlock()
	if err != nil {
		d.logger().Warn("remember the garbage collection", "err", err)
	}
	for _, it := range rep.Items {
		d.logger().Info("garbage collected", "kind", it.Kind, "path", it.Path, "bytes", it.Bytes)
	}
	d.logger().Info("garbage collection done", "trigger", rep.Trigger, "items", len(rep.Items), "freed", rep.FreedBytes, "diskFree", rep.DiskFree, "errors", rep.Errors)
	if freed != nil {
		d.eventHooks.publish(protocol.HookEvent{Type: protocol.HookHostGC, GC: freed})
	}
}

// collectWorktrees removes the worktrees of merged pull requests and of workspaces that were archived days ago, or on a low disk an hour ago, 0 for none, by the rules of workspace cleanup: uncommitted and unpushed work, local files, running sessions and pinned workspaces keep theirs, and so do projects with cleanup switched off.
func (d *Daemon) collectWorktrees(ctx context.Context, days int, dryRun bool) (items []protocol.GCItem, kept []protocol.GCKept, err error) {
	mode := cleanupMode{gc: true, archivedDays: days}
	if !dryRun {
		run, err := d.cleanUpWorkspaces(ctx, protocol.CleanupTriggerGC, nil, mode)
		var errs []error
		if err != nil {
			errs = append(errs, err)
		}
		for _, row := range run.Rows {
			switch row.Outcome {
			case protocol.CleanupRemoved:
				items = append(items, protocol.GCItem{Kind: protocol.GCWorktree, Path: row.Path, Bytes: row.SizeBytes, WorkspaceID: row.WorkspaceID, Title: row.Title})
			case protocol.CleanupKept:
				kept = append(kept, protocol.GCKept{Path: row.Path, WorkspaceID: row.WorkspaceID, Title: row.Title, Keep: row.Keep, DaysLeft: row.DaysLeft, PullRequest: row.PullRequest})
			case protocol.CleanupFailed:
				errs = append(errs, errors.New(row.Title+": "+row.Error))
			}
		}
		return items, kept, errors.Join(errs...)
	}
	cc, err := d.loadCleanupContext()
	if err != nil {
		return nil, nil, err
	}
	targets, err := d.gcTargets()
	merged := d.newMergedReader()
	if err != nil {
		return nil, nil, err
	}
	for _, ws := range targets {
		if ctx.Err() != nil {
			break
		}
		ws = merged.read(ctx, ws, false)
		_, v, _ := d.evaluateWorkspace(ctx, cc, ws, mode, time.Now().UTC())
		if v.action != protocol.CleanupDelete {
			if !cleanupUnwatched(v.keep) {
				k := protocol.GCKept{Path: ws.Cwd, WorkspaceID: ws.ID, Title: ws.Title, Keep: v.keep, DaysLeft: v.daysLeft}
				if v.reason == protocol.CleanupReasonMerged {
					k.PullRequest = cleanupStoredPR(ws).URL
				}
				kept = append(kept, k)
			}
			continue
		}
		size := worktree.MeasureSpace(ctx, ws.Cwd, cleanupSizeBudget).TotalBytes
		items = append(items, protocol.GCItem{Kind: protocol.GCWorktree, Path: ws.Cwd, Bytes: size, WorkspaceID: ws.ID, Title: ws.Title})
	}
	return items, kept, nil
}

// gcTargets lists the workspaces with a worktree on the disk that are archived or under the merged rule.
func (d *Daemon) gcTargets() ([]protocol.Workspace, error) {
	targets, err := d.cleanupTargets("")
	return slices.DeleteFunc(targets, func(ws protocol.Workspace) bool { return !ws.Archived && !d.workspaceMergedRuleOn(ws) }), err
}

// handleGCRPC serves gc.run.
func (d *Daemon) handleGCRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type != protocol.MsgGCRunReq {
		return false
	}
	var req protocol.GCRunRequest
	var rep protocol.GCReport
	// A request that cannot be read must not become one that deletes.
	err := json.Unmarshal(sm.Data, &req)
	if err == nil {
		// Not the client's context: a collection that began goes on when the client leaves.
		rep, err = d.collectGarbage(context.Background(), protocol.GCTriggerManual, req.DryRun)
	}
	d.sendSessionReply(client, protocol.MsgGCRunResp, sm.RequestID, rep, err)
	return true
}
