//go:build !js

package server

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// diskUseTimeout is how long a low disk waits to be reported until it is known what fills it. What was counted by then is reported.
	diskUseTimeout = 10 * time.Second
	diskUseWalks   = 4
	maxDiskUse     = 5
)

// measuredPressure is a pressure of the disk that is not reported yet.
type measuredPressure struct {
	host   *protocol.HookHost
	cancel context.CancelFunc
	done   chan struct{}
}

// measureLocked reports next once it is known what fills disk, or diskUseTimeout is over. The resource monitor, which waits for the caller, does not wait for that.
func (h *eventHooks) measureLocked(next *protocol.HookHost, disk protocol.DiskStatus) {
	ctx, cancel := context.WithTimeout(h.ctx, diskUseTimeout)
	m := &measuredPressure{host: next, cancel: cancel, done: make(chan struct{})}
	h.measuring = m
	go func() {
		defer close(m.done)
		defer cancel()
		use := h.d.diskUse(ctx, disk.Path)
		// host is read by hostPressure meanwhile.
		out := *next
		out.DiskUse = use
		h.publishPressure(&out)
	}()
}

// settlePressureLocked has the pressure that is being measured reported now, with what is known so far.
func (h *eventHooks) settlePressureLocked() {
	if h.measuring == nil {
		return
	}
	h.measuring.cancel()
	select {
	case <-h.measuring.done:
	case <-h.ctx.Done():
		// The daemon ends and publishes nothing more. A walk can hang on a network disk.
	}
	h.measuring = nil
}

// diskUse lists what takes the most space on the volume of path, of what Kaji knows about, until ctx ends.
func (d *Daemon) diskUse(ctx context.Context, path string) []protocol.HookDiskUse {
	var places []protocol.HookDiskUse
	add := func(u protocol.HookDiskUse) {
		u.Path = filepath.Clean(u.Path)
		if u.Path != "." && resources.SameVolume(u.Path, path) && !slices.ContainsFunc(places, func(p protocol.HookDiskUse) bool { return p.Path == u.Path }) {
			places = append(places, u)
		}
	}
	for _, dir := range d.gcBuildCaches(ctx) {
		add(protocol.HookDiskUse{Kind: protocol.DiskUseCache, Path: dir})
	}
	add(protocol.HookDiskUse{Kind: protocol.DiskUseHome, Path: d.cfgMgr.HomeDir()})
	// The worktree of an archived workspace can still be there.
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		d.logger().Warn("look for what fills the disk", "error", err)
	}
	// What was used last has most likely grown.
	slices.SortFunc(workspaces, func(a, b protocol.Workspace) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	for _, ws := range workspaces {
		if ws.Cwd != "" {
			add(protocol.HookDiskUse{Kind: protocol.DiskUseWorkspace, Path: ws.Cwd, WorkspaceID: ws.ID, Title: ws.Title})
		}
	}
	var mu sync.Mutex
	var out []protocol.HookDiskUse
	var walks errgroup.Group
	walks.SetLimit(diskUseWalks)
	for _, u := range places {
		walks.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			space := worktree.MeasureSpace(ctx, u.Path, worktree.SpaceBudget{MaxEntries: worktree.DefaultSpaceBudget.MaxEntries})
			if u.Bytes, u.Partial = space.TotalBytes, space.Partial; u.Bytes > 0 {
				mu.Lock()
				defer mu.Unlock()
				out = append(out, u)
			}
			return nil
		})
	}
	_ = walks.Wait()
	slices.SortFunc(out, func(a, b protocol.HookDiskUse) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Path, b.Path))
	})
	return out[:min(len(out), maxDiskUse)]
}
