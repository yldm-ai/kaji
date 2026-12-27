//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// tea api exits 0 on HTTP errors, so the answer has to tell.
func TestGiteaErrorsAreNotTakenForAnswers(t *testing.T) {
	const refused = `{"message":"token does not have the required scope","url":"https://codeberg.org/api/swagger"}`
	installFakeForgeCLI(t, map[string]string{
		"tea login list": `[{"name":"cb","url":"https://codeberg.org"}]`,
		"tea api --login cb repos/acme/rocket/pulls/3":           refused,
		"tea api --login cb repos/acme/rocket/issues/3/comments": `[]`,
		"tea api --login cb repos/acme/rocket/pulls/3/reviews":   `[]`,
	}, nil)
	repo, _ := newForgeRepo(t, "https://codeberg.org/acme/rocket.git", "feat/fuel")
	installFakeForgeInput(t, func(recordedRequest) (string, error) { return refused, nil })
	svc := NewService()
	ctx := context.Background()
	if err := svc.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: repo, Number: 3, Event: "APPROVE"}); err == nil || !strings.Contains(err.Error(), "required scope") {
		t.Errorf("a refused review: %v", err)
	}
	if snap, err := svc.ReadChangeRequest(ctx, "", "https://codeberg.org/acme/rocket/pulls/3"); err == nil || !strings.Contains(err.Error(), "required scope") {
		t.Errorf("a pull request that could not be read is %q, %v", snap.State, err)
	}
}

func TestForgeResolverKeepsOnlyAnswers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the ssh of this test is a shell script")
	}
	bin := t.TempDir()
	ssh := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	installFakeForgeCLI(t, map[string]string{"gh auth status --hostname git.example.org": "ok"}, nil)
	ctx := context.Background()
	stopped, stop := context.WithCancel(ctx)
	stop()

	ssh("exit 255")
	if h := defaultForgeResolver.sshHostname(ctx, "work"); h != "work" {
		t.Fatalf("an alias that ssh did not resolve is %q", h)
	}
	ssh("echo hostname git.example.org")
	if h := defaultForgeResolver.sshHostname(stopped, "work"); h != "work" {
		t.Fatalf("an alias nobody waited for is %q", h)
	}
	if h := defaultForgeResolver.sshHostname(ctx, "work"); h != "git.example.org" {
		t.Errorf("the alias is %q once ssh answers", h)
	}

	prev := forgeCLI
	forgeCLI = func(ctx context.Context, cwd, name string, args ...string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return prev(ctx, cwd, name, args...)
	}
	if id := defaultForgeResolver.resolveHost(stopped, "git.example.org"); id != "" {
		t.Fatalf("a probe nobody waited for found %q", id)
	}
	if id := defaultForgeResolver.resolveHost(ctx, "git.example.org"); id != "github" {
		t.Errorf("the host is %q once it is asked again", id)
	}
}

// gh pr create and gh pr merge run git, whose ssh waits for a network that is gone long after gh itself was stopped.
func TestForgeCommandEndsWithItsDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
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
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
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
