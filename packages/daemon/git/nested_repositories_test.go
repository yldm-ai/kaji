//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNestedRepositories(t *testing.T) {
	ctx := context.Background()
	git := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, append([]string{"-c", "user.name=Kaji Test", "-c", "user.email=test@kaji.dev"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		// prepare changes the pushed clone at dir, which lies in an ignored folder of the worktree f.wt.
		prepare func(t *testing.T, f sharedFixture, dir string)
		want    protocol.NestedRepositories
	}{
		{"pushed", func(*testing.T, sharedFixture, string) {}, protocol.NestedRepositories{}},
		{"changed file", func(t *testing.T, _ sharedFixture, dir string) {
			writeFile(t, filepath.Join(dir, "README.md"), "half done\n")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool"}}},
		{"new file", func(t *testing.T, _ sharedFixture, dir string) {
			writeFile(t, filepath.Join(dir, "new.txt"), "half done\n")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool"}}},
		{"commit on a branch that is not checked out", func(t *testing.T, _ sharedFixture, dir string) {
			git(t, dir, "checkout", "-q", "-b", "feat/more")
			git(t, dir, "commit", "-q", "--allow-empty", "-m", "feat: more")
			git(t, dir, "checkout", "-q", "main")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool"}}},
		{"commit without a branch", func(t *testing.T, _ sharedFixture, dir string) {
			git(t, dir, "checkout", "-q", "--detach")
			git(t, dir, "commit", "-q", "--allow-empty", "-m", "feat: more")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool"}}},
		{"stash", func(t *testing.T, _ sharedFixture, dir string) {
			writeFile(t, filepath.Join(dir, "README.md"), "half done\n")
			git(t, dir, "stash", "-q")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool"}}},
		{"no remote", func(t *testing.T, _ sharedFixture, dir string) {
			git(t, dir, "remote", "remove", "origin")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool"}}},
		{"nothing committed yet", func(t *testing.T, f sharedFixture, _ string) {
			git(t, f.wt, "init", "-q", filepath.Join("dist", "empty"))
		}, protocol.NestedRepositories{}},
		{"repository inside another one", func(t *testing.T, _ sharedFixture, dir string) {
			writeFile(t, filepath.Join(dir, ".git", "info", "exclude"), "deps/\n")
			git(t, dir, "init", "-q", "-b", "main", "deps/inner")
			git(t, filepath.Join(dir, "deps", "inner"), "commit", "-q", "--allow-empty", "-m", "feat: inner")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/tool/deps/inner"}}},
		{"damaged repository", func(t *testing.T, _ sharedFixture, dir string) {
			if err := os.Remove(filepath.Join(dir, ".git", "HEAD")); err != nil {
				t.Fatal(err)
			}
		}, protocol.NestedRepositories{Unreadable: []string{"dist/tool"}}},
		{"repository whose files are elsewhere", func(t *testing.T, f sharedFixture, dir string) {
			clean := filepath.Join(filepath.Dir(f.main), "clean")
			git(t, f.main, "clone", "-q", "-b", "main", filepath.Join(filepath.Dir(f.main), "origin.git"), clean)
			git(t, dir, "config", "core.worktree", clean)
			writeFile(t, filepath.Join(dir, "README.md"), "half done\n")
		}, protocol.NestedRepositories{Unreadable: []string{"dist/tool"}}},
		{"link to a repository outside", func(t *testing.T, f sharedFixture, dir string) {
			outside := filepath.Join(filepath.Dir(f.wt), "outside")
			if err := os.Rename(dir, outside); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(outside, "README.md"), "half done\n")
			if err := os.Symlink(outside, dir); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}, protocol.NestedRepositories{}},
		{"worktree of a repository outside", func(t *testing.T, f sharedFixture, _ string) {
			git(t, f.main, "worktree", "add", "-q", "-b", "feat/other", filepath.Join(f.wt, "dist", "other"))
			git(t, filepath.Join(f.wt, "dist", "other"), "commit", "-q", "--allow-empty", "-m", "feat: other")
		}, protocol.NestedRepositories{}},
		{"worktree of a repository outside on a ref of its own", func(t *testing.T, f sharedFixture, _ string) {
			dir := filepath.Join(f.wt, "dist", "other")
			git(t, f.main, "worktree", "add", "-q", "--detach", dir)
			git(t, dir, "commit", "-q", "--allow-empty", "-m", "feat: other")
			git(t, dir, "update-ref", "refs/worktree/mine", "HEAD")
			git(t, dir, "symbolic-ref", "HEAD", "refs/worktree/mine")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/other"}}},
		{"worktree of a repository outside with a change", func(t *testing.T, f sharedFixture, _ string) {
			git(t, f.main, "worktree", "add", "-q", "-b", "feat/other", filepath.Join(f.wt, "dist", "other"))
			writeFile(t, filepath.Join(f.wt, "dist", "other", "README.md"), "half done\n")
		}, protocol.NestedRepositories{Unsaved: []string{"dist/other"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSharedFixture(t)
			origin, dir := filepath.Join(filepath.Dir(f.main), "origin.git"), filepath.Join(f.wt, "dist", "tool")
			git(t, f.main, "clone", "-q", "--bare", ".", origin)
			git(t, f.main, "clone", "-q", "-b", "main", origin, dir)
			c.prepare(t, f, dir)
			svc := NewService()
			got := svc.NestedRepositories(ctx, f.wt)
			if !slices.Equal(got.Unsaved, c.want.Unsaved) || !slices.Equal(got.Unreadable, c.want.Unreadable) || got.Unknown {
				t.Fatalf("NestedRepositories = %+v, want %+v", got, c.want)
			}
			atRisk := svc.AtRiskLocalFiles(ctx, f.wt, f.main)
			for _, rel := range slices.Concat(got.Unsaved, got.Unreadable) {
				if !slices.Contains(atRisk.Unsaved, rel+"/") {
					t.Errorf("the files at risk %v do not name %s", atRisk.Unsaved, rel)
				}
			}
			err := svc.RemoveWorktree(ctx, f.main, f.wt, false)
			if !got.Risky() {
				if err != nil {
					t.Fatalf("RemoveWorktree = %v", err)
				}
				return
			}
			var refused *protocol.NestedRepositoriesError
			if !errors.As(err, &refused) {
				t.Fatalf("RemoveWorktree = %v", err)
			}
			if _, err := os.Stat(f.wt); err != nil {
				t.Fatalf("the refused removal took the worktree away: %v", err)
			}
			if err := svc.RemoveWorktree(ctx, f.main, f.wt, true); err != nil {
				t.Errorf("the forced removal = %v", err)
			}
		})
	}
}

// A search that does not reach the end says so, and the worktree stays.
// A plugin may give a workspace a clone in place of a worktree. Its other branches and its stashes are in no other repository.
func TestNestedRepositoriesCountACloneItself(t *testing.T) {
	ctx, f := context.Background(), newSharedFixture(t)
	clone := filepath.Join(t.TempDir(), "clone")
	mustGit(t, f.main, "clone", "--quiet", f.main, clone)
	svc := NewService()
	if err := svc.RefuseLosingRepositories(ctx, clone); err != nil {
		t.Fatalf("a clone with nothing of its own: %v", err)
	}
	writeFile(t, filepath.Join(clone, "README.md"), "half done\n")
	mustGit(t, clone, "stash")
	if err := svc.RefuseLosingRepositories(ctx, clone); err == nil {
		t.Fatal("the stash of the clone does not count")
	}
}

// git worktree remove takes a file that it was told to skip without a word, changed or not.
func TestRemoveWorktreeKeepsChangesGitSkips(t *testing.T) {
	ctx, f := context.Background(), newSharedFixture(t)
	mustGit(t, f.wt, "update-index", "--skip-worktree", "README.md")
	writeFile(t, filepath.Join(f.wt, "README.md"), "my own\n")
	svc := NewService()
	if err := svc.RemoveWorktree(ctx, f.main, f.wt, false); err == nil || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("removing it: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.wt, "README.md")); string(b) != "my own\n" {
		t.Fatalf("the file holds %q", b)
	}
	if err := svc.RemoveWorktree(ctx, f.main, f.wt, true); err != nil {
		t.Fatal(err)
	}
}

func TestNestedRepositoriesUnfinishedSearch(t *testing.T) {
	ctx := context.Background()
	f := newSharedFixture(t)
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(f.wt, "node_modules", name, "index.js"), "module.exports = 1\n")
	}
	svc := NewService()
	if got := svc.nestedRepositories(ctx, f.wt, 4); got.Risky() {
		t.Errorf("a search of all four folders = %+v", got)
	}
	if got := svc.nestedRepositories(ctx, f.wt, 3); !got.Unknown || !got.Risky() {
		t.Errorf("a search cut off at three folders = %+v", got)
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	closed := filepath.Join(f.wt, "node_modules", "a")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	if err := os.WriteFile(filepath.Join(closed, "probe"), nil, 0o600); err == nil {
		t.Skip("this system lets the owner in anyway")
	}
	var refused *protocol.NestedRepositoriesError
	if err := svc.RemoveWorktree(ctx, f.main, f.wt, false); !errors.As(err, &refused) || !refused.Repositories.Unknown {
		t.Errorf("RemoveWorktree with a folder that cannot be read = %v", err)
	}
	if _, err := os.Stat(f.wt); err != nil {
		t.Errorf("the refused removal took the worktree away: %v", err)
	}
}
