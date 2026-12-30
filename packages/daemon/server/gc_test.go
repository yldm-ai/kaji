//go:build !js

package server

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/system/gc"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gcBench is a daemon whose temporary directory, build cache and disk belong to the test.
type gcBench struct {
	d     *Daemon
	cl    *client.Client
	ctx   context.Context
	tmp   string
	cache string
	free  uint64
}

func newGCBench(t *testing.T) *gcBench {
	t.Helper()
	b := &gcBench{tmp: t.TempDir(), cache: t.TempDir(), free: 100 << 30}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	// The caches keep what is over their limit while the computer is short of CPU or memory, which other work on the test host must not decide.
	calm := resources.DefaultThresholds()
	calm.LoadEnter, calm.LoadSevere = math.Inf(1), math.Inf(1)
	calm.CPUEnter, calm.CPUSevere = math.Inf(1), math.Inf(1)
	calm.MemoryEnter, calm.MemorySevere = 0, 0
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", ResourceThresholds: &calm, GCBuildCaches: []string{b.cache}, GCDiskFree: func(string) uint64 { return b.free }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	b.d, b.ctx = d, ctx
	b.cl = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := b.cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.cl.Close() })
	// Only the collection looks here; the daemon has its own files elsewhere.
	t.Setenv("TMPDIR", b.tmp)
	t.Setenv("TMP", b.tmp)
	t.Setenv("GOTMPDIR", "")
	return b
}

// file writes a file that was last used hours ago.
func (b *gcBench) file(t *testing.T, path string, size, hours int) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Duration(hours) * time.Hour)
	for _, p := range []string{path, filepath.Dir(path)} {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func (b *gcBench) cacheEntry(t *testing.T, n, size, hours int) string {
	hash := fmt.Sprintf("%02x%062x", n, n)
	return b.file(t, filepath.Join(b.cache, hash[:2], hash+"-d"), size, hours)
}

func (b *gcBench) configure(t *testing.T, fn func(*protocol.GCConfig)) {
	t.Helper()
	if _, err := b.d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { fn(&c.GC) }); err != nil {
		t.Fatal(err)
	}
}

func gcPaths(items []protocol.GCItem) map[protocol.GCKind][]string {
	out := map[protocol.GCKind][]string{}
	for _, it := range items {
		out[it.Kind] = append(out[it.Kind], it.Path)
	}
	return out
}

func TestGarbageCollection(t *testing.T) {
	repo := seedCheckoutRepo(t)
	writeFile(t, repo, ".gitignore", ".env\n")
	gitCmd(t, repo, "add", ".gitignore")
	gitCmd(t, repo, "commit", "-m", "chore: ignore env")
	b := newGCBench(t)
	d, cl, ctx := b.d, b.cl, b.ctx

	create := func(branch string) protocol.Workspace {
		t.Helper()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, d, resp.Workspace.ID)
		return resp.Workspace
	}
	archive := func(ws protocol.Workspace, days int) {
		t.Helper()
		if _, err := cl.ArchiveWorkspace(ctx, ws.ID, false, false); err != nil {
			t.Fatal(err)
		}
		ws = backdateWorkspace(t, d, ws.ID, days)
		at := ws.CreatedAt
		ws.ArchivedAt = &at
		if _, err := d.store.SaveWorkspace(ws); err != nil {
			t.Fatal(err)
		}
	}
	done, dirty, unpushed, local, recent, active := create("feat/done"), create("feat/dirty"), create("feat/unpushed"), create("feat/local"), create("feat/recent"), create("feat/active")
	writeFile(t, dirty.Cwd, "app.txt", "half done\n")
	writeFile(t, unpushed.Cwd, "new.txt", "work\n")
	gitCmd(t, unpushed.Cwd, "add", ".")
	gitCmd(t, unpushed.Cwd, "commit", "-m", "feat: only here")
	writeFile(t, local.Cwd, ".env", "TOKEN=1\n")
	for _, ws := range []protocol.Workspace{done, dirty, unpushed, local} {
		archive(ws, 8)
	}
	archive(recent, 2)
	backdateWorkspace(t, d, active.ID, 100)

	builds := filepath.Join(d.cfgMgr.HomeDir(), "daemon-builds")
	b.file(t, filepath.Join(builds, "versions", "newest", "kaji-cli"), 3000, 5)
	b.file(t, filepath.Join(builds, "versions", "previous", "kaji-cli"), 3000, 7)
	oldBuild := filepath.Dir(b.file(t, filepath.Join(builds, "versions", "old", "kaji-cli"), 3000, 10))
	oldDownload := filepath.Dir(b.file(t, filepath.Join(builds, "downloads", "v0.0.0.1", "kaji-cli"), 3000, 10))
	oldTemp := filepath.Dir(b.file(t, filepath.Join(b.tmp, "go-build123", "x"), 3000, 48))
	oldEntry, newEntry := b.cacheEntry(t, 1, 4096, 100), b.cacheEntry(t, 2, 4096, 1)
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 4096.0 / (1 << 30) })

	want := map[protocol.GCKind][]string{
		protocol.GCDaemonBuild: {oldBuild}, protocol.GCDownload: {oldDownload}, protocol.GCTemp: {oldTemp},
		protocol.GCWorktree: {done.Cwd}, protocol.GCBuildCache: {b.cache},
	}
	check := func(rep protocol.GCReport) {
		t.Helper()
		got := gcPaths(rep.Items)
		for _, kind := range protocol.GCKinds {
			if !slices.Equal(got[kind], want[kind]) {
				t.Errorf("%s: %v, want %v", kind, got[kind], want[kind])
			}
		}
		kept := map[string]protocol.WorkspaceCleanupKeepCause{}
		for _, k := range rep.Kept {
			kept[k.WorkspaceID] = k.Keep
		}
		wantKept := map[string]protocol.WorkspaceCleanupKeepCause{dirty.ID: protocol.KeepUncommitted, unpushed.ID: protocol.KeepUnpushed, local.ID: protocol.KeepLocalFiles, recent.ID: protocol.KeepWaiting}
		for id, cause := range wantKept {
			if kept[id] != cause {
				t.Errorf("%s was kept because of %q, want %q", id, kept[id], cause)
			}
		}
		if len(kept) != len(wantKept) || len(rep.Errors) > 0 || rep.FreedBytes < 4*3000 {
			t.Errorf("report = %+v", rep)
		}
	}

	plan, err := cl.CollectGarbage(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	check(plan)
	for _, paths := range want {
		if _, err := os.Stat(paths[0]); err != nil {
			t.Fatalf("a dry run removed %s", paths[0])
		}
	}
	if st := d.gcStatus(); st.LastRunAt != nil || !st.Auto {
		t.Fatalf("status after a dry run = %+v", st)
	}

	rep, err := cl.CollectGarbage(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	check(rep)
	for _, path := range []string{oldBuild, oldDownload, oldTemp, done.Cwd, oldEntry} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
	for _, path := range []string{newEntry, filepath.Join(dirty.Cwd, "app.txt"), unpushed.Cwd, filepath.Join(local.Cwd, ".env"), recent.Cwd, active.Cwd} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s is gone", path)
		}
	}

	// The status, the control center and a new daemon on the same home know of it.
	raw, err := cl.DaemonStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := raw["gc"].(map[string]any); st == nil || st["totalFreedBytes"] != float64(rep.FreedBytes) {
		t.Fatalf("daemon status = %v", raw["gc"])
	}
	if host := d.control.status(ctx).Hosts[0]; host.GC == nil || host.GC.FreedBytes != rep.FreedBytes || host.GC.Freed[protocol.GCWorktree] == 0 {
		t.Fatalf("control status = %+v", host.GC)
	}
	if last := newCollector(d.cfgMgr.HomeDir()).lastFreed(); last == nil || last.FreedBytes != rep.FreedBytes {
		t.Fatalf("after a restart: %+v", last)
	}

	// A collection that finds nothing keeps what is known of the last one.
	if rep, err = cl.CollectGarbage(ctx, false); err != nil || rep.FreedBytes != 0 {
		t.Fatalf("second collection = %+v, %v", rep, err)
	}
	if st := d.gcStatus(); st.LastFreed == nil || st.LastRunAt.Before(st.LastFreed.At) {
		t.Fatalf("status = %+v", st)
	}
}

func TestGarbageCollectionOnALowDisk(t *testing.T) {
	b := newGCBench(t)
	entries := []string{b.cacheEntry(t, 1, 4096, 300), b.cacheEntry(t, 2, 4096, 200), b.cacheEntry(t, 3, 4096, 100)}
	cfg := b.d.cfgMgr.Config().GC
	if b.d.gcDiskLow(cfg) {
		t.Fatal("100 GB are not low")
	}
	b.free = 20 << 30
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerScheduled, false); err != nil || len(rep.Items) != 0 {
		t.Fatalf("a small cache on a disk with space: %+v, %v", rep, err)
	}
	// Two blocks short of half as much again as the threshold.
	b.configure(t, func(c *protocol.GCConfig) { c.LowDiskGB = 21 })
	cfg = b.d.cfgMgr.Config().GC
	if !b.d.gcDiskLow(cfg) {
		t.Fatal("20 GB of 21 are low")
	}
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 0 })
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, true); err != nil || len(rep.Items) != 0 {
		t.Fatalf("caches are to be left alone: %+v, %v", rep, err)
	}
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 20 })
	rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, false)
	if err != nil || rep.Trigger != protocol.GCTriggerLowDisk || len(rep.Items) != 1 || rep.Items[0].Files != len(entries) {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	b.configure(t, func(c *protocol.GCConfig) { c.LowDiskGB = 0 })
	if b.d.gcDiskLow(b.d.cfgMgr.Config().GC) {
		t.Fatal("0 switches the check off")
	}
}

// A host that keeps more free than the default is closed for work well above gc.low_disk_gb, so it has to collect there.
func TestGarbageCollectionFollowsThePlacementReserve(t *testing.T) {
	b := newGCBench(t)
	entries := []string{b.cacheEntry(t, 1, 4096, 300), b.cacheEntry(t, 2, 4096, 200)}
	b.free = 22 << 30
	low := func() bool { return b.d.gcDiskLow(b.d.gcConfig()) }
	set := func(key string, v any) {
		t.Helper()
		if _, err := b.d.cfgMgr.SetConfigValue(key, v); err != nil {
			t.Fatal(err)
		}
	}
	if low() {
		t.Fatal("22 GB are enough by default")
	}
	set("placement.min_free_disk_gb", 25)
	if !low() {
		t.Fatal("22 GB of 25 are low")
	}
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, true); err != nil || len(rep.Items) != 1 || rep.Items[0].Files != len(entries) {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	// It goes on until a host at work is open again.
	for free, want := range map[uint64]bool{29: true, 30: false} {
		if b.free = free << 30; low() != want {
			t.Errorf("%d GB: low = %v", free, !want)
		}
	}
	b.free = 22 << 30
	set("placement.role", protocol.HostRoleControl)
	if low() {
		t.Error("a control computer takes no placed work, so its reserve does not count")
	}
	set("placement.role", "")
	set("gc.low_disk_gb", 0)
	if low() {
		t.Error("0 switches the check off")
	}
}

func TestGarbageCollectionSettings(t *testing.T) {
	b := newGCBench(t)
	if got := b.d.cfgMgr.Config().GC; got != protocol.DefaultGCConfig() {
		t.Fatalf("defaults = %+v", got)
	}
	// A setting that is changed alone leaves the others at their defaults.
	if _, err := b.d.cfgMgr.SetConfigValue("gc.archived_worktree_days", 3); err != nil {
		t.Fatal(err)
	}
	want := protocol.DefaultGCConfig()
	want.ArchivedWorktreeDays = 3
	// A client saves the settings it sees, which these are not among.
	cfg, err := b.cl.GetDaemonConfig(b.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.cl.SetDaemonConfig(b.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := b.d.cfgMgr.Config().GC; got != want {
		t.Fatalf("settings = %+v, want %+v", got, want)
	}
	for key, bad := range map[string]any{"interval_hours": 0, "low_disk_gb": -1, "archived_worktree_days": -1, "build_cache_max_gb": -0.5, "temp_hours": -1} {
		if _, err := b.d.cfgMgr.SetConfigValue("gc."+key, bad); err == nil || !strings.Contains(err.Error(), "gc."+key) {
			t.Errorf("gc.%s = %v: %v", key, bad, err)
		}
	}
}

// The schedule goes on after a restart instead of starting over.
func TestGarbageCollectionSchedule(t *testing.T) {
	g := newCollector(t.TempDir())
	start, cfg := time.Now(), protocol.GCConfig{IntervalHours: 6}
	g.started = start
	if got := g.due(cfg); !got.Equal(start.Add(gcStartupDelay)) {
		t.Fatalf("first = %v", got.Sub(start))
	}
	last := start.Add(-time.Hour)
	g.record.LastRunAt = &last
	if got := g.due(cfg); !got.Equal(start.Add(5 * time.Hour)) {
		t.Fatalf("an hour after the last one = %v", got.Sub(start))
	}
	// A low disk does not wait for it, and between two full collections it gets short ones.
	g.record.UpkeepAt, g.record.Version = &start, Version
	for _, c := range []struct {
		now, last, lastLow time.Duration
		low                bool
		want               string
	}{
		{now: 20 * time.Minute, last: 0, lastLow: -time.Hour, want: ""},
		{now: 20 * time.Minute, last: 0, lastLow: -time.Hour, low: true, want: protocol.GCTriggerLowDisk},
		{now: 20 * time.Minute, last: 15 * time.Minute, lastLow: 15 * time.Minute, low: true, want: ""},
		{now: 25 * time.Minute, last: 15 * time.Minute, lastLow: 15 * time.Minute, low: true, want: protocol.GCTriggerUpkeep},
		{now: 30 * time.Minute, last: 0, lastLow: -time.Hour, want: protocol.GCTriggerUpkeep},
		{now: 5 * time.Hour, last: 5*time.Hour - time.Minute, lastLow: -time.Hour, want: protocol.GCTriggerScheduled},
	} {
		if got := g.trigger(cfg, start.Add(c.now), start.Add(c.last), start.Add(c.lastLow), c.low); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
	// A changed interval counts at once.
	if got := g.due(protocol.GCConfig{IntervalHours: 12}); !got.Equal(start.Add(11 * time.Hour)) {
		t.Fatalf("with a longer interval = %v", got.Sub(start))
	}
	last = start.Add(-100 * time.Hour)
	if got := g.due(cfg); !got.Equal(start.Add(gcStartupDelay)) {
		t.Fatalf("overdue = %v", got.Sub(start))
	}
}

// An update that replaced the daemon in the middle of a collection once put the next one off by hours, while 24 builds and 240 GB of build cache piled up.
func TestInterruptedGarbageCollectionStaysDue(t *testing.T) {
	b := newGCBench(t)
	old := b.cacheEntry(t, 1, 4096, 100)
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 1.0 / (1 << 30) })
	g := b.d.gc
	g.started = time.Now()
	first := g.started.Add(gcStartupDelay)
	for _, trigger := range []string{protocol.GCTriggerScheduled, protocol.GCTriggerUpkeep} {
		ctx, cancel := context.WithCancel(b.ctx)
		cancel()
		rep, err := b.d.collectGarbage(ctx, trigger, false)
		if err != nil || len(rep.Errors) == 0 {
			t.Fatalf("%s: an interrupted collection = %+v, %v", trigger, rep, err)
		}
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("an interrupted collection went on")
	}
	// What the next daemon reads.
	next := newCollector(b.d.cfgMgr.HomeDir())
	next.started = g.started
	if next.record.LastRunAt != nil || !next.due(b.d.cfgMgr.Config().GC).Equal(first) || !next.upkeepDue().Equal(first) {
		t.Fatalf("record = %+v", next.record)
	}
	if _, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerScheduled, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the next collection left the cache alone: %v", err)
	}
	next = newCollector(b.d.cfgMgr.HomeDir())
	if next.started = g.started; next.record.LastRunAt == nil || !next.due(b.d.cfgMgr.Config().GC).After(first) || !next.upkeepDue().After(first) {
		t.Fatalf("record = %+v", next.record)
	}
}

// Builds and caches of a busy host do not wait for the schedule, which stays as it is for everything else.
func TestGarbageCollectionUpkeep(t *testing.T) {
	repo := seedCheckoutRepo(t)
	b := newGCBench(t)
	// It would go with the next full collection.
	resp, err := b.cl.CreateWorkspace(b.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "done", CreateWorktree: true, BranchName: "feat/done", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitSetupDone(t, b.d, resp.Workspace.ID)
	if _, err := b.cl.ArchiveWorkspace(b.ctx, resp.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}
	ws := backdateWorkspace(t, b.d, resp.Workspace.ID, 8)
	at := ws.CreatedAt
	ws.ArchivedAt = &at
	if _, err := b.d.store.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	builds := filepath.Join(b.d.cfgMgr.HomeDir(), "daemon-builds", "versions")
	var stay, unused []string
	for i := range 20 {
		bin := b.file(t, filepath.Join(builds, fmt.Sprintf("0.2.0.%d", 200+i), "kaji-cli"), 3000, 22-i)
		if i < 18 {
			unused = append(unused, bin)
		} else {
			stay = append(stay, bin)
		}
	}
	temp := b.file(t, filepath.Join(b.tmp, "go-build123", "x"), 3000, 48)
	unused, stay = append(unused, b.cacheEntry(t, 1, 4096, 100)), append(stay, temp, b.cacheEntry(t, 2, 4096, 1), ws.Cwd)
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 4096.0 / (1 << 30) })
	b.d.gc.record.Errors = []string{"a worktree"}

	rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerUpkeep, false)
	if err != nil || len(rep.Errors) > 0 {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	if got := gcPaths(rep.Items); len(got[protocol.GCDaemonBuild]) != 18 || len(got[protocol.GCBuildCache]) != 1 || len(got) != 2 || len(rep.Kept) > 0 {
		t.Fatalf("items = %v, kept = %v", got, rep.Kept)
	}
	for _, path := range unused {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
	for _, path := range stay {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s is gone", path)
		}
	}
	st := b.d.gcStatus()
	if st.LastRunAt != nil || st.LastFreed == nil || st.LastFreed.Trigger != protocol.GCTriggerUpkeep || !slices.Equal(st.Errors, []string{"a worktree"}) {
		t.Fatalf("status = %+v", st)
	}
	if plan, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerScheduled, true); err != nil || !slices.Equal(gcPaths(plan.Items)[protocol.GCWorktree], []string{ws.Cwd}) {
		t.Fatalf("a full collection = %+v, %v", plan, err)
	}
}

func TestGarbageCollectionUpkeepSchedule(t *testing.T) {
	g := newCollector(t.TempDir())
	start := time.Now()
	g.started = start
	last := start.Add(-10 * time.Minute)
	g.record.UpkeepAt, g.record.Version = &last, Version
	if got := g.upkeepDue(); !got.Equal(last.Add(gcUpkeepInterval)) {
		t.Fatalf("ten minutes after the last one = %v", got.Sub(start))
	}
	// The daemon of another version did the last one, so its build and the one before may be left over.
	g.record.Version = "0.0.0.1"
	if got := g.upkeepDue(); !got.Equal(start.Add(gcStartupDelay)) {
		t.Fatalf("after an update = %v", got.Sub(start))
	}
}

// The upkeep once cut the build cache again and again while the work directories of killed builds held twice as much.
func TestDeadGoBuildsGoBeforeTheCache(t *testing.T) {
	b := newGCBench(t)
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }
	entry := b.cacheEntry(t, 1, 4096, 100)
	dead := b.file(t, filepath.Join(b.tmp, "go-build1", "x"), 3000, 4)
	stay := []string{
		entry,
		b.file(t, filepath.Join(b.tmp, "go-build2", "x"), 3000, 2),
		b.file(t, filepath.Join(b.tmp, "kaji-check-1", "log"), 3000, 48),
	}
	// The disk is low for as long as the dead build is there.
	b.d.opts.GCDiskFree = func(string) uint64 {
		if there(dead) {
			return 1 << 30
		}
		return 100 << 30
	}
	b.configure(t, func(c *protocol.GCConfig) { c.TempHours = 0 })
	plan, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerUpkeep, true)
	if err != nil || len(gcPaths(plan.Items)[protocol.GCTemp]) != 0 {
		t.Fatalf("0 hours keep temporary files: %+v, %v", plan, err)
	}
	b.configure(t, func(c *protocol.GCConfig) { c.TempHours = 24 })
	rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerUpkeep, false)
	if err != nil || len(rep.Errors) > 0 || len(rep.Items) != 1 || rep.Items[0].Path != filepath.Dir(dead) {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	for _, path := range stay {
		if !there(path) {
			t.Errorf("%s is gone", path)
		}
	}
}

// A cache can be on a disk of its own, by a link or by GOCACHE.
func TestGarbageCollectionOnALowCacheDisk(t *testing.T) {
	b := newGCBench(t)
	b.d.opts.GCDiskFree = func(dir string) uint64 {
		if dir == b.cache {
			return 1 << 30
		}
		return 100 << 30
	}
	if _, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerUpkeep, false); err != nil {
		t.Fatal(err)
	}
	if !b.d.gcDiskLow(b.d.cfgMgr.Config().GC) {
		t.Fatal("the disk of the cache is low")
	}
}

// A cache over its limit once lost what a running build had read as soon as the disk was low.
func TestALowDiskKeepsTheCacheOfABuild(t *testing.T) {
	const block = 4096
	b, building := capBench(t, block)
	b.free = 10 << 30
	for i, hours := range []int{0, 3, 0} {
		b.cacheEntry(t, i, block, hours)
	}
	for _, step := range []struct {
		building bool
		left     int64
	}{{true, 2}, {false, 1}} {
		building.Store(step.building)
		if _, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerUpkeep, false); err != nil {
			t.Fatal(err)
		}
		if got := cacheBytes(t, b.cache) / block; got != step.left {
			t.Fatalf("building %v: %d entries are left, want %d", step.building, got, step.left)
		}
	}
}

// With next to nothing left on the disk, builds that never pause do not keep a cache above its limit. What a program has open stays, and so does what fits into the limit.
func TestAFullDiskHoldsTheCacheOfABuildAtItsLimit(t *testing.T) {
	const block = 4096
	b, building := capBench(t, block)
	b.free = 1 << 30
	openPath := b.cacheEntry(t, 0, block, 0)
	b.cacheEntry(t, 1, block, 0)
	b.cacheEntry(t, 2, block, 0)
	f, err := os.Open(openPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	building.Store(true)
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, false); err != nil || len(rep.Errors) > 0 {
		t.Fatalf("report = %+v, err = %v", rep, err)
	}
	if _, err := os.Stat(openPath); err != nil {
		t.Fatalf("open cache entry was removed: %v", err)
	}
	if got := cacheBytes(t, b.cache); got != block {
		t.Fatalf("forced cleanup left %d bytes, want %d", got, block)
	}
}

func TestControlCenterReportsGarbageCollection(t *testing.T) {
	b := newFilterBench(t, "[host.gc]")
	b.host(protocol.HookEvent{Type: protocol.HookHostGC})
	b.host(protocol.HookEvent{Type: protocol.HookHostGC, GC: &protocol.GCSummary{FreedBytes: 7}})
	select {
	case ev := <-b.got:
		if ev.Type != protocol.HookHostGC || ev.GC == nil || ev.GC.FreedBytes != 7 || ev.HostName != "alpha" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no event")
	}
	if b.h.gc == nil || b.h.gc.FreedBytes != 7 {
		t.Fatalf("host = %+v", b.h.gc)
	}
}

// Tests, and the daemons they start, run as the user, whose caches and temporary files are not theirs.
func TestCollectionOfATestLeavesTheAccountAlone(t *testing.T) {
	b := newGCBench(t)
	b.free = 1 << 30
	t.Setenv("GOCACHE", b.cache)
	t.Setenv("GOLANGCI_LINT_CACHE", b.cache)
	entry := b.cacheEntry(t, 1, 100, 1000)
	temp := b.file(t, filepath.Join(b.tmp, "kaji-check-1", "log"), 100, 1000)
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }

	b.d.opts.GCBuildCaches = nil
	set := accountTemp
	t.Cleanup(func() { accountTemp = set })
	accountTemp = b.tmp
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, false); err != nil || !there(entry) || !there(temp) {
		t.Fatalf("it removed %+v, %v", rep.Items, err)
	}

	// The same files go where the test says that they are its own.
	accountTemp, b.d.opts.GCBuildCaches = set, []string{b.cache}
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, false); err != nil || there(entry) || there(temp) {
		t.Fatalf("it removed %+v, %v", rep.Items, err)
	}
}

// A node that lives for hours would never reach the days that an archived worktree waits.
func TestArchivedWorktreesGoOnALowDisk(t *testing.T) {
	repo := seedCheckoutRepo(t)
	b := newGCBench(t)
	archived := func(branch string) protocol.Workspace {
		t.Helper()
		resp, err := b.cl.CreateWorkspace(b.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, b.d, resp.Workspace.ID)
		if _, err := b.cl.ArchiveWorkspace(b.ctx, resp.Workspace.ID, false, false); err != nil {
			t.Fatal(err)
		}
		ws := backdateWorkspace(t, b.d, resp.Workspace.ID, 1)
		at := ws.CreatedAt
		ws.ArchivedAt = &at
		if _, err := b.d.store.SaveWorkspace(ws); err != nil {
			t.Fatal(err)
		}
		return ws
	}
	done, dirty := archived("feat/done"), archived("feat/dirty")
	writeFile(t, dirty.Cwd, "app.txt", "half done\n")
	collect := func() []string {
		t.Helper()
		rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, false)
		if err != nil || len(rep.Errors) > 0 {
			t.Fatalf("report = %+v, %v", rep, err)
		}
		return gcPaths(rep.Items)[protocol.GCWorktree]
	}
	if got := collect(); len(got) != 0 {
		t.Fatalf("a day after the archive, on a disk with space: %v", got)
	}
	b.free = 8 << 30
	if got := collect(); !slices.Equal(got, []string{done.Cwd}) {
		t.Fatalf("on a low disk: %v, want %s", got, done.Cwd)
	}
	if _, err := os.Stat(filepath.Join(dirty.Cwd, "app.txt")); err != nil {
		t.Error("unsaved work is gone")
	}
}

func TestCacheLimitFitsTheDisk(t *testing.T) {
	for _, c := range []struct {
		maxGB       float64
		total, want int64
	}{{20, 40, 10}, {20, 100, 20}, {20, 0, 20}, {5, 40, 5}} {
		if got := cacheLimit(c.maxGB, uint64(c.total)<<30); got != c.want<<30 {
			t.Errorf("%v GB on a disk of %d: %d", c.maxGB, c.total, got>>30)
		}
	}
}

// capBench is a daemon whose build cache may hold limit bytes, with an answer of the test to whether a build runs.
func capBench(t *testing.T, limit int64) (*gcBench, *atomic.Bool) {
	b, building := newGCBench(t), new(atomic.Bool)
	b.d.opts.GCBuilding = func(context.Context) bool { return building.Load() }
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = float64(limit) / (1 << 30) })
	return b, building
}

func cacheBytes(t *testing.T, dir string) int64 {
	t.Helper()
	res, err := gc.PruneCache(t.Context(), dir, 1<<60, 0, time.Now(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	return res.Total
}

// What builds added a moment ago goes as soon as none runs, also when the build came and went unseen.
func TestCachesAreCappedBetweenBuilds(t *testing.T) {
	const block = 4096
	b, building := capBench(t, 4*block)
	now, w := time.Now(), cacheWatch{}
	step := func(want int64, what string) {
		t.Helper()
		// As if the last time was long ago.
		w.tried = time.Time{}
		if err := b.d.capCaches(b.ctx, &w, now); err != nil {
			t.Fatal(err)
		}
		if got := cacheBytes(t, b.cache); got != want*block {
			t.Fatalf("%s: %d entries, want %d", what, got/block, want)
		}
	}
	fill := func(from, to int) {
		for i := from; i < to; i++ {
			path := b.cacheEntry(t, i, block, 0)
			// cacheEntry gives the directory the time of the entry, which is before that of the last collection here.
			at := time.Now().Add(time.Second)
			if err := os.Chtimes(filepath.Dir(path), at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	building.Store(true)
	fill(0, 10)
	step(10, "a build runs")
	building.Store(false)
	step(4, "the build ended")
	if w.settled.IsZero() {
		t.Fatal("a cache at its limit is not settled")
	}
	fill(10, 13)
	w.settled = time.Now()
	step(4, "a build that nobody saw")

	fill(20, 30)
	w.tried = time.Now()
	if err := b.d.capCaches(b.ctx, &w, time.Now()); err != nil || cacheBytes(t, b.cache) == 4*block {
		t.Fatalf("read the whole cache again at once: %v", err)
	}
	b.configure(t, func(c *protocol.GCConfig) { c.Auto = false })
	before := cacheBytes(t, b.cache)
	step(before/block, "switched off")
}

// A cache that grows again just after a cap is checked must not wait a full minute for enforcement.
func TestCachesAreRecappedAfterRegrowth(t *testing.T) {
	const block = 4096
	b, building := capBench(t, 4*block)
	now := time.Now()
	for i := range 6 {
		path := b.cacheEntry(t, i, block, 3)
		at := now.Add(-3 * time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	var w cacheWatch
	if err := b.d.capCaches(b.ctx, &w, now); err != nil {
		t.Fatal(err)
	}
	if got := cacheBytes(t, b.cache); got != 4*block {
		t.Fatalf("initial cap left %d bytes, want %d", got, 4*block)
	}
	for i := 6; i < 8; i++ {
		b.cacheEntry(t, i, block, 0)
	}
	building.Store(false)
	if err := b.d.capCaches(b.ctx, &w, now.Add(gcCapTick)); err != nil {
		t.Fatal(err)
	}
	if got := cacheBytes(t, b.cache); got != 4*block {
		t.Fatalf("regrowth was not recapped promptly: %d bytes, want %d", got, 4*block)
	}
}

// A host that always builds has no pause, and what is older than gc.CacheGrace must not wait for the upkeep.
func TestCachesAreCappedWhileBuildsRun(t *testing.T) {
	const block = 4096
	b, building := capBench(t, 4*block)
	building.Store(true)
	for i := range 6 {
		b.cacheEntry(t, i, block, 3)
	}
	for i := 6; i < 9; i++ {
		b.cacheEntry(t, i, block, 0)
	}
	now := time.Now()
	for _, step := range []struct {
		since time.Duration
		want  int64
	}{{gcCapBuildingInterval - time.Second, 9}, {gcCapBuildingInterval, 4}} {
		w := cacheWatch{building: now.Add(-step.since)}
		if err := b.d.capCaches(b.ctx, &w, now); err != nil {
			t.Fatal(err)
		}
		if got := cacheBytes(t, b.cache) / block; got != step.want {
			t.Fatalf("%v after the last time: %d entries, want %d", step.since, got, step.want)
		}
	}
}

// Sources that differ each time, as those of many branches do, fill a cache with entries that nothing uses again.
func TestRealBuildsStayBelowTheLimit(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip(err)
	}
	const limit, packages, size = 24 << 20, 16, 1 << 20
	b, building := capBench(t, limit)
	src := t.TempDir()
	writeFile(t, src, "go.mod", "module example.com/capped\n\ngo 1.24\n")
	build := func(round int) {
		t.Helper()
		for i := range packages {
			dir := filepath.Join(src, fmt.Sprintf("p%d", i))
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			text := strings.Repeat(fmt.Sprintf("%04d%04d", round, i), size/8)
			writeFile(t, dir, "p.go", fmt.Sprintf("package p%d\n\nvar Text = %q\n", i, text))
		}
		cmd := exec.CommandContext(b.ctx, "go", "build", "./...")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "GOCACHE="+b.cache, "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	var w cacheWatch
	var added, last int64
	for round := range 8 {
		building.Store(true)
		build(round)
		w.tried = time.Time{}
		if err := b.d.capCaches(b.ctx, &w, time.Now()); err != nil {
			t.Fatal(err)
		}
		full := cacheBytes(t, b.cache)
		added += full - last
		building.Store(false)
		if err := b.d.capCaches(b.ctx, &w, time.Now()); err != nil {
			t.Fatal(err)
		}
		last = cacheBytes(t, b.cache)
		t.Logf("build %d: %.1f MB, then %.1f MB", round+1, float64(full)/(1<<20), float64(last)/(1<<20))
		if last > limit {
			t.Fatalf("build %d left %d bytes, more than %d", round+1, last, limit)
		}
	}
	// Without the cap all of it would still be there, and a cap that empties the cache would be none.
	if added < 3*limit || last < limit*3/4 {
		t.Fatalf("the builds added %d bytes and %d stayed, with a limit of %d", added, last, limit)
	}
	// What is gone is built again.
	build(0)
}
