//go:build !js

package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceWatcherUnwatchOnArchive(t *testing.T) {
	b := newGCBench(t)
	d, cl, ctx := b.d, b.cl, b.ctx
	repo := seedCheckoutRepo(t)

	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "watch-unwatch",
		CreateWorktree: true,
		BranchName:     "watch-unwatch",
		BaseBranch:     "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitSetupDone(t, d, resp.Workspace.ID)
	ws := resp.Workspace
	abs := absRootFast(ws.Cwd)

	// Start watching the workspace (as checkout status requests and daemon startup do).
	d.watcher.Watch(ws.Cwd)
	d.watcher.mu.Lock()
	_, watchedBefore := d.watcher.roots[abs]
	d.watcher.mu.Unlock()
	if !watchedBefore {
		t.Fatalf("expected active workspace %s to be watched", abs)
	}

	// Archiving without removing the worktree still unwatches the directory so archived worktrees do not keep FSEvents/rescan churn alive.
	if _, err := cl.ArchiveWorkspace(ctx, ws.ID, false, false); err != nil {
		t.Fatal(err)
	}
	d.watcher.mu.Lock()
	_, watchedAfter := d.watcher.roots[abs]
	d.watcher.mu.Unlock()
	if watchedAfter {
		t.Fatalf("expected archived workspace %s to be unwatched", abs)
	}
}

func TestWorkspaceWatcherUnwatchReleasesDirectories(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := startWorkspaceWatcher(nil, func(string, protocol.CheckoutStatus) {}, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	w.Watch(dir)
	abs, _ := filepath.Abs(dir)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		wr := w.roots[abs]
		ready := wr != nil && wr.ready
		w.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.Unwatch(dir)
	w.mu.Lock()
	_, hasRoot := w.roots[abs]
	used := w.used
	dirCount := len(w.dirRoots)
	w.mu.Unlock()
	if hasRoot || used != 0 || dirCount != 0 {
		t.Fatalf("after Unwatch: hasRoot=%v used=%d dirRoots=%d, want false/0/0", hasRoot, used, dirCount)
	}
}
