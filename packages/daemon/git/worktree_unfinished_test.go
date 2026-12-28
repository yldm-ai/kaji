//go:build !windows && !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// cutOff makes a worktree at dir and returns the journal as it was while the hook ran, which is what a daemon that is killed then leaves behind.
func (r *testRepo) cutOff(branch, dir string) *os.File {
	r.t.Helper()
	path, saved := filepath.Join(r.root, "journal"), filepath.Join(r.root, "saved")
	r.hook("cp '" + path + "' '" + saved + "'")
	journal, err := os.Create(path)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { journal.Close() })
	if _, err := r.svc.CreateWorktree(WithWorktreeJournal(r.ctx, journal), r.dir, branch, "main", dir); err != nil {
		r.t.Fatal(err)
	}
	if info, err := journal.Stat(); err != nil || info.Size() != 0 {
		r.t.Fatalf("the journal of a finished worktree: %+v, %v", info, err)
	}
	r.hook("")
	left, err := os.OpenFile(saved, os.O_RDWR, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { left.Close() })
	return left
}

func TestUnfinishedWorktreeIsDiscarded(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, r *testRepo, dir string){
		"whole": func(*testing.T, *testRepo, string) {},
		"files missing": func(t *testing.T, r *testRepo, dir string) {
			for _, name := range []string{"app.txt", ".git"} {
				if err := os.Remove(filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
		},
		"folder gone":     func(t *testing.T, r *testRepo, dir string) { _ = os.RemoveAll(dir) },
		"only the branch": func(t *testing.T, r *testRepo, dir string) { r.git("worktree", "remove", "--force", dir) },
		"build output": func(t *testing.T, r *testRepo, dir string) {
			r.writeIn(r.dir, ".git/info/exclude", "node_modules\n")
			r.writeIn(dir, "node_modules/left-pad/index.js", "x\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			dir := filepath.Join(r.root, "wt")
			journal := r.cutOff("feat/new", dir)
			damage(t, r, dir)
			for range 2 {
				if err := r.svc.DiscardUnfinishedWorktree(r.ctx, journal, time.Now()); err != nil {
					t.Fatal(err)
				}
				r.wantNothingLeft(dir, "feat/new")
			}
			if _, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/new", "main", dir); err != nil {
				t.Fatalf("the same worktree could not be created afterwards: %v", err)
			}
		})
	}
}

func TestDiscardingAnUnfinishedWorktreeKeepsWhatWasThereBefore(t *testing.T) {
	r := newTestRepo(t)
	r.git("branch", "feat/mine")
	dir := filepath.Join(r.root, "wt")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DiscardUnfinishedWorktree(r.ctx, r.cutOff("feat/mine", dir), time.Now()); err != nil {
		t.Fatal(err)
	}
	if !localBranchExists(r.ctx, r.dir, "feat/mine") {
		t.Error("the branch that existed before was deleted")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("the empty folder: %v, %v", entries, err)
	}
	if list := r.git("worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("git still lists the worktree:\n%s", list)
	}
}

func TestUnfinishedWorktreeWithWorkInItStays(t *testing.T) {
	for name, work := range map[string]func(r *testRepo, dir string){
		"new file":     func(r *testRepo, dir string) { r.writeIn(dir, "notes.txt", "mine\n") },
		"changed file": func(r *testRepo, dir string) { r.writeIn(dir, "app.txt", "mine\n") },
		"ignored file": func(r *testRepo, dir string) {
			r.writeIn(r.dir, ".git/info/exclude", ".env\n")
			r.writeIn(dir, ".env", "KEY=1\n")
		},
		"commit":         func(r *testRepo, dir string) { r.gitIn(dir, "commit", "--allow-empty", "-m", "mine") },
		"other checkout": func(r *testRepo, dir string) { r.gitIn(dir, "checkout", "-b", "feat/other") },
		"repository": func(r *testRepo, dir string) {
			if err := os.RemoveAll(dir); err != nil {
				r.t.Fatal(err)
			}
			r.git("clone", "--quiet", r.dir, dir)
		},
		"branch in another worktree": func(r *testRepo, dir string) {
			r.git("worktree", "remove", "--force", dir)
			r.git("worktree", "add", dir+"-2", "feat/new")
		},
		"moved branch": func(r *testRepo, dir string) {
			r.git("worktree", "remove", "--force", dir)
			r.git("commit", "--allow-empty", "-m", "next")
			r.git("branch", "--force", "feat/new", "main")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			dir := filepath.Join(r.root, "wt")
			journal := r.cutOff("feat/new", dir)
			work(r, dir)
			state := func() string {
				files, _ := filepath.Glob(filepath.Join(r.root, "wt*", "*"))
				return strings.Join(files, "\n") + r.git("worktree", "list", "--porcelain") + r.git("for-each-ref")
			}
			before := state()
			if err := r.svc.DiscardUnfinishedWorktree(r.ctx, journal, time.Now()); err == nil {
				t.Error("it says that nothing is left")
			}
			if now := state(); now != before {
				t.Errorf("before:\n%s\nafter:\n%s", before, now)
			}
		})
	}
	t.Run("made after this daemon started", func(t *testing.T) {
		r := newTestRepo(t)
		dir := filepath.Join(r.root, "wt")
		if err := r.svc.DiscardUnfinishedWorktree(r.ctx, r.cutOff("feat/new", dir), time.Now().Add(-time.Hour)); err == nil {
			t.Error("it says that nothing is left")
		}
		if _, err := os.Stat(filepath.Join(dir, "app.txt")); err != nil {
			t.Error(err)
		}
	})
}

// A removal that was cut off goes on whatever the hook had written, but not over what came later.
func TestCutOffRemovalOfAWorktreeGoesOn(t *testing.T) {
	r := newTestRepo(t)
	dir := filepath.Join(r.root, "wt")
	journal := r.cutOff("feat/new", dir)
	head := strings.TrimSpace(r.git("rev-parse", "main"))
	r.writeIn(dir, "from-the-hook.txt", "x\n")
	if err := os.Remove(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	u := unfinishedWorktree{RepoRoot: r.dir, Dir: dir, Branch: "feat/new", NewBranch: true, Commit: head, Removing: true}
	if err := (&worktreeJournal{journal}).write(u); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "app.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DiscardUnfinishedWorktree(r.ctx, journal, time.Now()); err == nil {
		t.Error("a file that was written later did not count")
	}
	if err := os.Remove(filepath.Join(dir, "app.txt")); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DiscardUnfinishedWorktree(r.ctx, journal, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.wantNothingLeft(dir, "feat/new")
}

func TestJournalOfAFailedWorktreeSaysThatNothingIsLeft(t *testing.T) {
	r := newTestRepo(t)
	r.git("branch", "feat/theirs")
	journal, err := os.Create(filepath.Join(r.root, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	if err := r.svc.DiscardUnfinishedWorktree(r.ctx, journal, time.Now()); err == nil {
		t.Error("an empty journal says that nothing is left")
	}
	dir := filepath.Join(r.root, "wt")
	// Somebody made the branch after the caller had looked.
	if err := r.svc.addWorktree(WithWorktreeJournal(r.ctx, journal), r.dir, dir, "feat/theirs", true, "-b", "feat/theirs", dir, "main"); err == nil {
		t.Fatal("made a branch that is there")
	}
	if err := r.svc.DiscardUnfinishedWorktree(r.ctx, journal, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !localBranchExists(r.ctx, r.dir, "feat/theirs") {
		t.Error("somebody else's branch was deleted")
	}
}

// The daemon can be gone while git or a hook is still at work.
func TestAHookAtWorkKeepsTheJournalLocked(t *testing.T) {
	r := newTestRepo(t)
	started, path := filepath.Join(r.root, "started"), filepath.Join(r.root, "journal")
	r.hook("touch '" + started + "'; sleep 60")
	lock, err := config.LockFile(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.svc.CreateWorktree(WithWorktreeJournal(ctx, lock.File()), r.dir, "feat/new", "main", filepath.Join(r.root, "wt"))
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
	if err := lock.File().Close(); err != nil {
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
