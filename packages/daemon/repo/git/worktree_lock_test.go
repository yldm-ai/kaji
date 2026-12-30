//go:build !windows && !js

package git_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
)

// The daemon can be gone while git or a hook is still at work.
func TestAHookAtWorkKeepsTheJournalLocked(t *testing.T) {
	svc, dir, root := git.NewHookedRepo(t, func(root string) string { return "touch '" + filepath.Join(root, "started") + "'; sleep 60" })
	started, path := filepath.Join(root, "started"), filepath.Join(root, "journal")
	lock, err := config.LockFile(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	jctx := git.WithWorktreeJournal(ctx, lock.File())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = svc.CreateWorktree(jctx, dir, "feat/new", "main", filepath.Join(root, "wt"))
	}()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the hook did not start")
		}
	}
	// The end of a process closes its files and does not unlock them.
	if err := git.CloseWorktreeJournal(jctx); err != nil {
		t.Fatal(err)
	}
	if next, err := config.LockFile(path, 0); err == nil {
		next.Release()
		t.Error("the lock was free while the hook ran")
	}
	cancel()
	<-done
	next, err := config.LockFile(path, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	next.Release()
}
