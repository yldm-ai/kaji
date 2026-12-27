//go:build !js && !windows

package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// countGit makes the git commands that follow go into a log and returns a function that takes what came so far, one line for each process.
func countGit(t *testing.T) func() []string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho \"$1\" >> '"+log+"'\nexec '"+real+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		b, _ := os.ReadFile(log)
		_ = os.Remove(log)
		return strings.Fields(string(b))
	}
}

// TestCheckpointStartsFewProcesses pins a checkpoint from a folder of the repository. Starting processes is what makes one slow on a busy machine.
func TestCheckpointStartsFewProcesses(t *testing.T) {
	const ref = "refs/kaji/test"
	for _, tc := range []struct {
		name, folder, format string
		commit               bool
		processes            int
	}{
		{"commit", "repo", "sha1", true, 6},
		{"SHA-256", "repo", "sha256", true, 6},
		{"no commit", "repo", "sha1", false, 0},
		{"SHA-256 without a commit", "repo", "sha256", false, 0},
		{"line break in the name", "re\npo", "sha1", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, tc.folder)
			mustGit(t, root, "init", "--quiet", "-b", "main", "--object-format="+tc.format, dir)
			r := &testRepo{t: t, dir: dir, root: root, ctx: t.Context()}
			want, parent := "new.txt\nsub/a.txt", ""
			r.write("sub/a.txt", "one\n")
			if tc.commit {
				r.git("add", "-A")
				r.git("-c", "user.name=t", "-c", "user.email=t@kaji.dev", "commit", "--quiet", "-m", "one")
				parent = r.git("rev-parse", "HEAD")
			}
			r.write("sub/a.txt", "two\n")
			r.write("new.txt", "new\n")
			taken := countGit(t)
			sha, err := PinCheckpoint(t.Context(), filepath.Join(dir, "sub"), ref)
			if err != nil {
				t.Fatal(err)
			}
			if ran := taken(); tc.processes > 0 && len(ran) != tc.processes {
				t.Errorf("%d processes, want %d: %v", len(ran), tc.processes, ran)
			}
			if got := r.git("rev-parse", ref); got != sha {
				t.Errorf("%s is %s, want %s", ref, got, sha)
			}
			if got := r.git("show", "--no-patch", "--format=%P", sha); got != parent {
				t.Errorf("parent %q, want %q", got, parent)
			}
			if got := r.git("ls-tree", "-r", "--name-only", sha); got != want {
				t.Errorf("files %q, want %q", got, want)
			}
			if got := r.git("show", sha+":sub/a.txt"); got != "two" {
				t.Errorf("sub/a.txt is %q", got)
			}
		})
	}
}
