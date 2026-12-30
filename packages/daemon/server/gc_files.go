//go:build !js && !ios && !android

package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/system/gc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// accountTemp is the temporary directory of this user, which a test can replace by one of its own.
var accountTemp = os.TempDir()

// buildCaches returns the build caches of this user, none in a test and in the daemons that it starts: a daemon that a test left behind once removed entries that builds on the same computer were using.
func buildCaches(ctx context.Context) []string {
	if testing.Testing() {
		return nil
	}
	return gc.BuildCaches(ctx)
}

// gcBuilding reports whether a build runs that may be reading a cache.
func (d *Daemon) gcBuilding(ctx context.Context) (since time.Time, running bool) {
	if d.opts.GCBuilding != nil {
		return time.Time{}, d.opts.GCBuilding(ctx)
	}
	return gc.Building(ctx)
}

// cacheWatch remembers when the build caches were last cut down to their limit (Daemon.capCaches).
type cacheWatch struct {
	// tried is when it was last begun in a pause, and settled when it last ended without a build at work.
	tried, settled time.Time
	// building is when it was last done while a build ran. It is apart from tried, so that it does not hold back the next pause.
	building time.Time
}

// capCaches cuts the build caches down to their limit if anything was added to them since they were last there: as soon as no build runs, and every gcCapBuildingInterval while one does, which keeps what a build may be reading. It is asked every few seconds, so that it finds the short time between two builds of a busy host and also sees what a build added that nobody saw run.
func (d *Daemon) capCaches(ctx context.Context, w *cacheWatch, now time.Time) error {
	cfg := d.gcConfig()
	if !cfg.Auto || cfg.BuildCacheMaxGB <= 0 || now.Sub(w.tried) < gcCapTick {
		return nil
	}
	// Avoid walking and pruning build caches every few seconds during severe CPU/memory pressure unless disk space is actually low.
	severe := d.isSevereCPUMemPressure()
	if severe && !d.gcDiskLow(cfg) {
		return nil
	}
	if severe && now.Sub(w.building) < gcCapBuildingInterval {
		return nil
	}
	d.gc.mu.Lock()
	caches := d.gc.caches
	d.gc.mu.Unlock()
	if len(caches) == 0 {
		if caches = d.gcBuildCaches(ctx); len(caches) == 0 {
			// Looking for them starts the go command, so it is not done every time.
			w.tried = now
			return nil
		}
		d.gc.mu.Lock()
		d.gc.caches = caches
		d.gc.mu.Unlock()
	}
	if !slices.ContainsFunc(caches, func(dir string) bool { return gc.CacheChangedSince(dir, w.settled) }) {
		return nil
	}
	_, building := d.gcBuilding(ctx)
	if building && now.Sub(w.building) < gcCapBuildingInterval {
		return nil
	}
	if _, err := d.collectGarbage(ctx, protocol.GCTriggerUpkeep, false); err != nil {
		return err
	}
	if building {
		w.building = now
		return nil
	}
	w.tried = now
	// A build that started meanwhile kept what it may read, and adds more.
	if _, building := d.gcBuilding(ctx); !building {
		w.settled = w.tried
	}
	return nil
}

// collectFiles removes unused daemon versions and old temporary files, with onlyGoBuilds of the latter just what killed Go builds left.
func collectFiles(ctx context.Context, home string, cfg protocol.GCConfig, onlyGoBuilds, dryRun bool) ([]protocol.GCItem, error) {
	var items []protocol.GCItem
	versions, err := devrelease.PruneVersions(ctx, home, Version, dryRun)
	for _, v := range versions {
		kind := protocol.GCDaemonBuild
		if v.Download {
			kind = protocol.GCDownload
		}
		items = append(items, protocol.GCItem{Kind: kind, Path: v.Dir, Bytes: v.Bytes})
	}
	if cfg.TempHours == 0 || testing.Testing() && os.TempDir() == accountTemp {
		return items, err
	}
	inUse := func(dir string) ([]fs.FileInfo, error) { return devrelease.RunningIn(ctx, dir) }
	age := time.Duration(cfg.TempHours) * time.Hour
	places := gc.GoBuildPlaces(age)
	if !onlyGoBuilds {
		places = gc.TempPlaces(filepath.Join(home, "daemon-builds"), age)
	}
	temps, tempErr := gc.PruneTemp(ctx, places, time.Now(), inUse, dryRun)
	for _, t := range temps {
		items = append(items, protocol.GCItem{Kind: protocol.GCTemp, Path: t.Path, Bytes: t.Bytes})
	}
	return items, errors.Join(err, tempErr)
}

func collectCache(ctx context.Context, dir string, limit, free int64, building gc.BuildingFunc, dryRun, pressure bool) ([]protocol.GCItem, error) {
	prune := gc.PruneCache
	if pressure {
		prune = gc.PruneCacheUnderPressure
	}
	res, err := prune(ctx, dir, limit, free, time.Now(), building, dryRun)
	if res.Files == 0 {
		return nil, err
	}
	return []protocol.GCItem{{Kind: protocol.GCBuildCache, Path: dir, Bytes: res.Bytes, Files: res.Files, TotalBytes: res.Total, ShortBytes: res.Short}}, err
}
