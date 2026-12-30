//go:build !js

package git

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// submoduleTree returns a linked worktree with a submodule, whose repository no main checkout has.
func submoduleTree(t *testing.T) (r remoteRepo, tree, sub string) {
	t.Helper()
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	r = newRemoteRepo(t)
	lib, work := filepath.Join(r.root, "lib.git"), filepath.Join(r.root, "lib")
	r.gitIn(r.root, "init", "-q", "--bare", "-b", "main", lib)
	r.gitIn(r.root, "clone", "-q", lib, work)
	r.writeIn(work, "lib.txt", "one\n")
	r.gitIn(work, "add", ".")
	r.gitIn(work, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "lib")
	r.gitIn(work, "push", "-q", "origin", "HEAD:main")
	tree, _ = r.branchOff("feat", "main")
	r.gitIn(tree, "submodule", "add", "-q", "-b", "main", lib, "lib")
	r.gitIn(tree, "commit", "-q", "-m", "use lib")
	r.gitIn(tree, "push", "-q", "origin", "feat")
	sub = filepath.Join(tree, "lib")
	r.gitIn(sub, "config", "user.name", "a")
	r.gitIn(sub, "config", "user.email", "a@example.com")
	return r, tree, sub
}

// TestUnsavedWorkOfSubmodules: git status of the repository around a submodule is clean while the submodule has work that is nowhere else.
func TestUnsavedWorkOfSubmodules(t *testing.T) {
	r, tree, sub := submoduleTree(t)
	check := func(name string, want ...string) {
		t.Helper()
		got, err := r.svc.UnsavedWork(r.ctx, tree, r.dir)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v, want %q", name, got, err, want)
		}
	}
	check("a pushed submodule")
	r.writeIn(sub, "lib.txt", "two\n")
	r.gitIn(sub, "commit", "-q", "-am", "two")
	r.gitIn(tree, "commit", "-q", "-am", "use the new lib")
	r.gitIn(tree, "push", "-q", "origin", "feat")
	check("a commit of the submodule that only its superproject pushed", "unsaved work of the submodule lib")
	if err := r.svc.SalvageBundle(r.ctx, []string{r.dir, tree}, filepath.Join(r.root, "work.bundle")); err == nil {
		t.Error("the bundle claims to have the submodule")
	}
	r.gitIn(sub, "push", "-q", "origin", "HEAD:main")
	check("a pushed commit")
	r.gitIn(tree, "config", "submodule.lib.ignore", "all")
	r.writeIn(sub, "lib.txt", "three\n")
	check("a change that git status was told to ignore", "unsaved work of the submodule lib")
}

// TestWorktreeWithSubmodules: git removes a worktree with a submodule only by force, which takes the repository of the submodule away. Kaji removes it once all of the work in there is somewhere else.
func TestWorktreeWithSubmodules(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(r remoteRepo, tree, sub string)
		unsaved []string
		refused string
	}{
		{"pushed", func(remoteRepo, string, string) {}, nil, ""},
		{"a commit that only the superproject pushed", func(r remoteRepo, tree, sub string) {
			r.writeIn(sub, "lib.txt", "two\n")
			r.gitIn(sub, "commit", "-q", "-am", "two")
			r.gitIn(tree, "commit", "-q", "-am", "use the new lib")
			r.gitIn(tree, "push", "-q", "origin", "feat")
		}, []string{"lib"}, "lib"},
		{"a stash", func(r remoteRepo, _, sub string) {
			r.writeIn(sub, "lib.txt", "two\n")
			r.gitIn(sub, "stash", "-q")
		}, []string{"lib"}, "lib"},
		{"a branch that is not checked out", func(r remoteRepo, _, sub string) {
			r.gitIn(sub, "checkout", "-q", "-b", "more")
			r.gitIn(sub, "commit", "-q", "--allow-empty", "-m", "more")
			r.gitIn(sub, "checkout", "-q", "main")
		}, []string{"lib"}, "lib"},
		{"a repository in an ignored folder of it", func(r remoteRepo, _, sub string) {
			exclude, err := runGit(r.ctx, sub, "rev-parse", "--git-path", "info/exclude")
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, strings.TrimSpace(exclude), "deps/\n")
			r.gitIn(sub, "init", "-q", "-b", "main", "deps/inner")
			r.gitIn(filepath.Join(sub, "deps", "inner"), "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "--allow-empty", "-m", "inner")
		}, []string{"lib/deps/inner"}, "lib/deps/inner"},
		{"a new file beside it", func(r remoteRepo, tree, _ string) {
			r.writeIn(tree, "new.txt", "new\n")
		}, nil, "modified or untracked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, tree, sub := submoduleTree(t)
			c.prepare(r, tree, sub)
			if got := r.svc.NestedRepositories(r.ctx, tree); !slices.Equal(got.Unsaved, c.unsaved) || len(got.Unreadable) > 0 || got.Unknown {
				t.Errorf("NestedRepositories = %+v, want %q", got, c.unsaved)
			}
			hidden := slices.DeleteFunc(slices.Clone(c.unsaved), func(rel string) bool { return rel == "lib" })
			if got := r.svc.HiddenRepositories(r.ctx, tree); !slices.Equal(got.Unsaved, hidden) {
				t.Errorf("HiddenRepositories = %+v, want %q", got, hidden)
			}
			atRisk := r.svc.AtRiskLocalFiles(r.ctx, tree, r.dir)
			for _, rel := range c.unsaved {
				if !slices.Contains(atRisk.Unsaved, rel+"/") {
					t.Errorf("the files at risk %v do not name %s", atRisk.Unsaved, rel)
				}
			}
			err := r.svc.RemoveWorktree(r.ctx, r.dir, tree, false)
			_, stat := os.Stat(sub)
			if c.refused == "" {
				if err != nil || stat == nil {
					t.Fatalf("RemoveWorktree = %v, the submodule: %v", err, stat)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.refused) || stat != nil {
				t.Fatalf("RemoveWorktree = %v, the submodule: %v; want an error that names %s", err, stat, c.refused)
			}
			if err := r.svc.RemoveWorktree(r.ctx, r.dir, tree, true); err != nil {
				t.Errorf("the forced removal = %v", err)
			}
		})
	}
}

// TestSalvageStateChangesWithTheWork: an archive is complete as long as the state is the one from before it was packed.
func TestSalvageStateChangesWithTheWork(t *testing.T) {
	r, tree, sub := submoduleTree(t)
	state := func() string {
		t.Helper()
		var b strings.Builder
		if err := r.svc.SalvageState(r.ctx, []string{r.dir, tree}, &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	r.writeIn(tree, "a.txt", "one\n")
	last := state()
	if state() != last {
		t.Error("looking changed the state")
	}
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"a changed file", func() { r.writeIn(tree, "a.txt", "two\n") }},
		{"a staged file", func() { r.gitIn(tree, "add", "a.txt") }},
		{"a stash", func() { r.gitIn(tree, "stash", "-q") }},
		{"a commit", func() { r.gitIn(tree, "commit", "-q", "--allow-empty", "-m", "empty") }},
		{"a branch", func() { r.git("branch", "other") }},
		{"a file of a submodule", func() { r.writeIn(sub, "new.txt", "new\n") }},
	} {
		c.do()
		now := state()
		if now == last {
			t.Errorf("%s does not change the state", c.name)
		}
		last = now
	}
}
