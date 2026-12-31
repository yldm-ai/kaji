//go:build unix && !ios && !android

package devrelease

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAnUnpackThatFailsEndsTheBuild has tar stop at once, as when the disk is full or the system kills it, while git still has much more to write than fits in a pipe.
func TestAnUnpackThatFailsEndsTheBuild(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "large"), make([]byte, 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "-m", "large"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tar"), []byte("#!/bin/sh\necho 'No space left on device' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := extractGitArchive(ctx, repo, "HEAD", t.TempDir())
	if ctx.Err() != nil {
		t.Fatal("git waits for a tar that is gone")
	}
	if err == nil || !strings.Contains(err.Error(), "No space left on device") {
		t.Fatalf("err = %v, want what tar said", err)
	}
}
