//go:build !js && !windows

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gh pr create and gh pr merge run git, whose ssh waits for a network that is gone long after gh itself was stopped.
func TestForgeCommandEndsWithItsDeadline(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nsleep 20\necho done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for name, run := range map[string]func(context.Context) error{
		"a request of a forge": func(ctx context.Context) error { _, err := runForgeCLI(ctx, dir, "gh", "api", "user"); return err },
		"a merge":              func(ctx context.Context) error { _, err := runGH(ctx, dir, "pr", "merge"); return err },
		"a question": func(ctx context.Context) error {
			_, err := runGHTimeout(ctx, dir, time.Minute, "pr", "view")
			return err
		},
		"a new pull request": func(ctx context.Context) error {
			_, err := NewService().CreatePR(ctx, dir, "Title", "", "", false)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			start := time.Now()
			if err := run(ctx); err == nil {
				t.Error("a command that was stopped succeeded")
			}
			if took := time.Since(start); took > 15*time.Second {
				t.Errorf("it took %s to give up", took)
			}
		})
	}
}

// The credential cache of git, for one, goes on after gh pr create and keeps its output open.
func TestForgeCommandThatLeavesSomethingRunningSucceeds(t *testing.T) {
	setDuration(t, &gitGrace, 200*time.Millisecond)
	bin, dir := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\nsleep 20 &\ncase \"$2\" in\ncreate) echo https://github.com/acme/rocket/pull/7 ;;\nview) exit 1 ;;\n*) echo '[]' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	start := time.Now()
	if pr, err := NewService().CreatePR(t.Context(), dir, "Title", "", "", false); err != nil || pr.Number != 7 {
		t.Errorf("the new pull request is %+v, %v", pr, err)
	}
	if _, err := NewService().ListGitHubIssues(t.Context(), dir, "open", 5); err != nil {
		t.Errorf("issues: %v", err)
	}
	if out, err := runGH(t.Context(), dir, "pr", "list"); err != nil || strings.TrimSpace(string(out)) != "[]" {
		t.Errorf("a list is %q, %v", out, err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("it took %s", took)
	}
}
