//go:build !js

package git

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestCommitsWithTheirPatchOnARemoteAreSaved: a commit that was rebased or cherry-picked into main is not lost with the machine, but anything that differs is.
func TestCommitsWithTheirPatchOnARemoteAreSaved(t *testing.T) {
	type local func(r remoteRepo, tree string)
	commit := func(r remoteRepo, tree, name, content string) {
		r.writeIn(tree, name, content)
		r.gitIn(tree, "add", "-A")
		r.gitIn(tree, "commit", "-q", "-m", name)
	}
	// land applies the commits of the tree to main with other hashes, on top of a commit of somebody else.
	land := func(r remoteRepo, tree string, revs ...string) {
		r.gitIn(r.other, "pull", "-q")
		commit(r, r.other, "other.txt", "somebody else\n")
		r.gitIn(r.other, "fetch", "-q", tree, "HEAD")
		for _, rev := range revs {
			r.gitIn(r.other, "cherry-pick", "--allow-empty", r.gitIn(tree, "rev-parse", rev))
		}
		r.gitIn(r.other, "push", "-q", "origin", "main")
	}
	for name, c := range map[string]struct {
		do    local
		saved bool
	}{
		"one commit": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			land(r, tree, "HEAD")
		}, true},
		"several commits": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			commit(r, tree, "dir/:b *.txt", "b\n")
			land(r, tree, "HEAD~1", "HEAD")
		}, true},
		"a binary file": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.bin", "a\x00b")
			land(r, tree, "HEAD")
		}, true},
		"it was changed again on main": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			land(r, tree, "HEAD")
			commit(r, r.other, "a.txt", "later\n")
			r.gitIn(r.other, "push", "-q", "origin", "main")
		}, true},
		"nothing of it": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			land(r, tree)
		}, false},
		"one of two": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			commit(r, tree, "b.txt", "b\n")
			land(r, tree, "HEAD~1")
		}, false},
		"other white space": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.py", "if a:\n  b()\n  c()\n")
			commit(r, r.other, "a.py", "if a:\n  b()\nc()\n")
			r.gitIn(r.other, "push", "-q", "origin", "main")
		}, false},
		"another binary file": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.bin", "a\x00b")
			commit(r, r.other, "a.bin", "a\x00c")
			r.gitIn(r.other, "push", "-q", "origin", "main")
		}, false},
		"an attribute hides the content": {func(r remoteRepo, tree string) {
			r.writeIn(tree, ".gitattributes", "*.dat -diff\n")
			commit(r, tree, "a.dat", "mine\n")
			r.writeIn(r.other, ".gitattributes", "*.dat -diff\n")
			commit(r, r.other, "a.dat", "theirs\n")
			r.gitIn(r.other, "push", "-q", "origin", "main")
		}, false},
		"another mode": {func(r remoteRepo, tree string) {
			r.writeIn(tree, "run.sh", "true\n")
			if err := os.Chmod(filepath.Join(tree, "run.sh"), 0o755); err != nil {
				r.t.Fatal(err)
			}
			commit(r, tree, "b.txt", "b\n")
			r.writeIn(r.other, "run.sh", "true\n")
			commit(r, r.other, "b.txt", "b\n")
			r.gitIn(r.other, "push", "-q", "origin", "main")
		}, false},
		"an empty commit": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			r.gitIn(tree, "commit", "-q", "--allow-empty", "-m", "notes")
			land(r, tree, "HEAD~1")
		}, false},
		"a merge with changes of its own": {func(r remoteRepo, tree string) {
			commit(r, tree, "a.txt", "a\n")
			land(r, tree, "HEAD")
			r.gitIn(tree, "fetch", "-q", "origin")
			r.gitIn(tree, "merge", "-q", "--no-commit", "--no-ff", "origin/main")
			commit(r, tree, "only-in-the-merge.txt", "x\n")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRemoteRepo(t)
			tree, _ := r.branchOff("feat", "main")
			c.do(r, tree)
			check := func(when string, saved bool) {
				t.Helper()
				want := []string{UnpushedCommits}
				if saved {
					want = nil
				}
				for _, dir := range []string{tree, r.dir} {
					if got, err := r.svc.UnsavedWork(r.ctx, dir, r.dir); err != nil || !slices.Equal(got, want) {
						t.Errorf("%s, %s: %q %v, want %q", when, filepath.Base(dir), got, err, want)
					}
				}
			}
			check("before the fetch", false)
			if fetched, err := r.svc.FreshenDefaultBranch(r.ctx, tree); err != nil || !fetched {
				t.Fatal(fetched, err)
			}
			check("after the fetch", c.saved)
			// A new commit is not covered by what was found before.
			commit(r, tree, "new.txt", "new\n")
			check("with one more commit", false)
		})
	}
}
