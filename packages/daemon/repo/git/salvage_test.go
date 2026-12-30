//go:build !js

package git

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSalvageBundleBringsEverythingBack restores what only one computer had into a fresh clone of the remote.
func TestSalvageBundleBringsEverythingBack(t *testing.T) {
	r := newTestRepo(t)
	remote, clone, tree := filepath.Join(r.root, "remote.git"), filepath.Join(r.root, "clone"), filepath.Join(r.root, "side")
	r.git("init", "--bare", "-b", "main", remote)
	r.git("remote", "add", "origin", remote)
	r.git("push", "-q", "origin", "main")
	r.gitIn(r.root, "clone", "-q", remote, clone)

	for _, name := range []string{"first", "second"} {
		r.write("app.txt", name+" stash\n")
		r.git("stash", "push", "-m", name)
	}
	r.git("branch", "feature")
	r.git("worktree", "add", "-q", tree, "feature")
	r.writeIn(tree, "feature.txt", "committed\n")
	r.gitIn(tree, "add", ".")
	r.gitIn(tree, "commit", "-q", "-m", "never pushed")
	r.git("checkout", "-q", "--detach")
	r.write("detached.txt", "on no branch\n")
	r.commitAll("detached")
	r.write("app.txt", "staged\n")
	r.git("add", "app.txt")
	r.write("app.txt", "changed again\n")
	r.write("new.txt", "untracked\n")
	before := r.git("status", "--porcelain")

	file := filepath.Join(r.root, "work.bundle")
	if err := r.svc.SalvageBundle(r.ctx, []string{r.dir, tree}, file); err != nil {
		t.Fatal(err)
	}
	if after := r.git("status", "--porcelain"); after != before {
		t.Errorf("the checkout changed from %q to %q", before, after)
	}
	if left := r.git("for-each-ref", salvageRefs); left != "" {
		t.Errorf("refs left behind: %s", left)
	}
	r.gitIn(clone, "fetch", "-q", file, "refs/*:refs/salvaged/*")
	for spec, want := range map[string]string{
		"heads/feature:feature.txt":        "committed",
		"kaji/salvage/1/head:feature.txt":  "committed",
		"kaji/salvage/0/head:detached.txt": "on no branch",
		"kaji/salvage/0/files:app.txt":     "changed again",
		"kaji/salvage/0/files:new.txt":     "untracked",
		"kaji/salvage/0/staged:app.txt":    "staged",
		"kaji/salvage/stash/0:app.txt":     "second stash",
		"kaji/salvage/stash/1:app.txt":     "first stash",
	} {
		if got := r.gitIn(clone, "show", "refs/salvaged/"+spec); got != want {
			t.Errorf("%s = %q, want %q", spec, got, want)
		}
	}
}

// TestSalvageBundleRefusesWhatItWouldLose: such repositories have to be copied as folders.
func TestSalvageBundleRefusesWhatItWouldLose(t *testing.T) {
	for name, change := range map[string]func(r *testRepo){
		"LFS content": func(r *testRepo) {
			if err := os.MkdirAll(filepath.Join(r.dir, ".git", "lfs", "objects"), 0o755); err != nil {
				r.t.Fatal(err)
			}
		},
		"a repository inside": func(r *testRepo) {
			inner := filepath.Join(r.dir, "inner")
			r.git("init", "-q", inner)
			r.writeIn(inner, "a.txt", "a")
			r.gitIn(inner, "add", ".")
			r.gitIn(inner, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "inner")
		},
		"a skipped file": func(r *testRepo) {
			r.git("update-index", "--skip-worktree", "app.txt")
			r.write("app.txt", "mine\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			change(r)
			if err := r.svc.SalvageBundle(r.ctx, []string{r.dir}, filepath.Join(r.root, "work.bundle")); err == nil {
				t.Fatal("the bundle claims to have everything")
			}
		})
	}
}
