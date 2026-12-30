//go:build !js

package githost

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOpenScopeDirectParity(t *testing.T) {
	f := newFixture(t)
	sub := filepath.Join(f.repo, "nested", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	linkedSub := filepath.Join(f.linked, "sub")
	if err := os.MkdirAll(linkedSub, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, cwd := range []string{f.repo, sub, f.linked, linkedSub} {
		realCwd, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			t.Fatal(err)
		}
		sc, ok := openScopeDirect(cwd, realCwd)
		if !ok || sc == nil {
			t.Fatalf("openScopeDirect(%q) fell back unexpectedly", cwd)
		}
		if sc.cwd != realCwd || sc.asked != cwd {
			t.Fatalf("cwd/asked mismatch: %+v", sc)
		}
		if len(sc.trees) != 2 {
			t.Fatalf("openScopeDirect(%q) trees = %v, want 2 worktrees", cwd, sc.trees)
		}
		realRepo, _ := filepath.EvalSymlinks(f.repo)
		realLinked, _ := filepath.EvalSymlinks(f.linked)
		if !slices.Contains(sc.trees, realRepo) || !slices.Contains(sc.trees, realLinked) {
			t.Fatalf("openScopeDirect(%q) missing worktree: %v", cwd, sc.trees)
		}
	}

	// Inside .git must fall back (not handled as a worktree).
	realDotGit, _ := filepath.EvalSymlinks(filepath.Join(f.repo, ".git"))
	if _, ok := openScopeDirect(realDotGit, realDotGit); ok {
		t.Fatal("openScopeDirect accepted .git directory directly")
	}

	// Non-git directory must fall back and fail cleanly via openScope.
	nonGit := t.TempDir()
	realNonGit, _ := filepath.EvalSymlinks(nonGit)
	if _, ok := openScopeDirect(nonGit, realNonGit); ok {
		t.Fatal("openScopeDirect accepted non-git directory")
	}
	if _, err := openScope(f.ctx, nonGit); err == nil {
		t.Fatal("openScope succeeded on non-git directory")
	}

	// core.worktree in config must fall back to git subprocess.
	gitT(t, f.repo, "config", "core.worktree", f.repo)
	realRepo, _ := filepath.EvalSymlinks(f.repo)
	if _, ok := openScopeDirect(f.repo, realRepo); ok {
		t.Fatal("openScopeDirect did not fall back when core.worktree is set")
	}
	if sc, err := openScope(f.ctx, f.repo); err != nil || sc == nil {
		t.Fatalf("openScope fallback failed: %v", err)
	}
}

func TestWithinPathFastPathParity(t *testing.T) {
	cases := [][2]string{
		{"/a/b/c", "/a/b"},
		{"/a/b", "/a/b"},
		{"/a/bc", "/a/b"},
		{"/a", "/a/b"},
		{"/a/b/c", "/"},
		{"/", "/"},
		{"/a/b/..", "/a/b"},
		{"/a/b/../c", "/a/b"},
		{"/a/b/", "/a/b"},
	}
	for _, tc := range cases {
		got := within(tc[0], tc[1])
		rel, err := filepath.Rel(tc[1], tc[0])
		want := err == nil && filepath.IsLocal(rel)
		if got != want {
			t.Errorf("within(%q, %q) = %v, want %v", tc[0], tc[1], got, want)
		}
	}
}

// The scope makes the git directories readable, and .git and commondir are files that can name any directory, so what is no repository to git is none here.
func TestOpenScopeTakesOnlyRepositories(t *testing.T) {
	for _, c := range []struct {
		name string
		// make lays out the workspace at dir; outside holds a file that must stay out of reach.
		make func(t *testing.T, dir, outside string)
	}{
		{"a commondir that names another folder", func(t *testing.T, dir, outside string) {
			gitT(t, dir, "init", "-q", "-b", "main")
			writeT(t, filepath.Join(dir, ".git", "commondir"), outside+"\n")
		}},
		{"a .git file that names another folder", func(t *testing.T, dir, outside string) {
			writeT(t, filepath.Join(outside, "HEAD"), "ref: refs/heads/main\n")
			writeT(t, filepath.Join(dir, ".git"), "gitdir: "+outside+"\n")
		}},
		{"a HEAD that names nothing", func(t *testing.T, dir, outside string) {
			gitT(t, dir, "init", "-q", "-b", "main")
			writeT(t, filepath.Join(dir, ".git", "HEAD"), "main\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir, outside := filepath.Join(base, "app"), filepath.Join(base, "private")
			writeT(t, filepath.Join(dir, "a.txt"), "one\n")
			writeT(t, filepath.Join(outside, "secret.txt"), "secret\n")
			c.make(t, dir, outside)
			sc, err := openScope(t.Context(), dir)
			if err == nil {
				_, find := sc.find(filepath.Join(outside, "secret.txt"))
				t.Fatalf("it is a repository with the git directories %v; the file outside: %v", sc.gitDirs, find)
			}
		})
	}
}
