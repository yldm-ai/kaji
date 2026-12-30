//go:build !js

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A worktree on a disk that is not connected looks like a deleted one. Work on another worktree of the repository must not drop its record, or it is no worktree any more when the disk is back.
func TestWorktreesOnADiskThatIsAwayStay(t *testing.T) {
	for name, work := range map[string]func(r *testRepo, dir string) error{
		"forgetting a deleted worktree": func(r *testRepo, dir string) error {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			return r.svc.ForgetWorktree(r.ctx, r.dir, dir)
		},
		"finishing a removal": func(r *testRepo, dir string) error {
			return r.svc.FinishWorktreeRemoval(r.ctx, r.dir, dir, true)
		},
		"restoring a partial worktree": func(r *testRepo, dir string) error {
			if err := os.RemoveAll(worktreeRecord(dir)); err != nil {
				return err
			}
			return r.svc.RestorePartialWorktree(r.ctx, r.dir, "feat", "main", dir)
		},
		"a restore that fails": func(r *testRepo, dir string) error {
			r.git("worktree", "add", filepath.Join(r.root, "taken"), "main~0", "-b", "taken")
			if err := os.RemoveAll(worktreeRecord(dir)); err != nil {
				return err
			}
			if err := r.svc.RestorePartialWorktree(r.ctx, r.dir, "taken", "main", dir); err == nil {
				r.t.Error("a branch that another worktree has was restored")
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			disk, dir := filepath.Join(r.root, "disk"), filepath.Join(r.root, "wt")
			away := filepath.Join(disk, "away")
			r.git("worktree", "add", away, "-b", "away")
			r.writeIn(away, "app.txt", "mine\n")
			r.git("worktree", "add", dir, "-b", "feat")
			if err := os.Rename(disk, disk+".off"); err != nil {
				t.Fatal(err)
			}
			if err := work(r, dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(disk+".off", disk); err != nil {
				t.Fatal(err)
			}
			if got := r.gitIn(away, "status", "--porcelain"); got != "M app.txt" || r.svc.CurrentBranch(r.ctx, away) != "away" {
				t.Fatalf("on %q with the status %q", r.svc.CurrentBranch(r.ctx, away), got)
			}
		})
	}
}

func TestForgetWorktree(t *testing.T) {
	r := newTestRepo(t)
	dir, link := filepath.Join(r.root, "real", "wt"), filepath.Join(r.root, "link")
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(dir), link); err != nil {
		t.Skip(err)
	}
	forget := func(path string) bool {
		t.Helper()
		if err := r.svc.ForgetWorktree(r.ctx, r.dir, path); err != nil {
			t.Fatal(err)
		}
		// knowsWorktree compares paths that exist, so git is asked: the temporary directory is behind a link on macOS.
		return !strings.Contains(r.git("worktree", "list", "--porcelain"), filepath.Join("real", "wt"))
	}
	if err := r.svc.ForgetWorktree(r.ctx, r.dir, dir); err != nil {
		t.Fatalf("a repository without worktrees: %v", err)
	}
	r.git("worktree", "add", dir, "-b", "feat")
	if forget(dir) {
		t.Fatal("a worktree that is there was forgotten")
	}
	r.git("worktree", "lock", dir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if forget(dir) {
		t.Fatal("a locked worktree was forgotten")
	}
	r.git("worktree", "unlock", dir)
	if !forget(filepath.Join(link, "wt")) {
		t.Fatal("a deleted worktree is still known by its path through a link")
	}
	r.git("worktree", "add", dir, "feat")
}
