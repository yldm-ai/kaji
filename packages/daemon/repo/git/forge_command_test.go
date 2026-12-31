//go:build !js && !windows

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/githubtokens"
	"github.com/yldm-ai/kaji/packages/protocol"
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

type memorySecrets map[string]string

func (m memorySecrets) Get(k string) (string, bool, error) { v, ok := m[k]; return v, ok, nil }
func (m memorySecrets) Set(k, v string) error              { m[k] = v; return nil }
func (m memorySecrets) Delete(k string) error              { delete(m, k); return nil }

// The host is not signed in and the first token is used up, so only the second one gets an answer.
func TestEveryGitHubCommandGoesOnWithTheNextToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	fakeGHScript(t, `case "$GH_TOKEN" in
second_dummy) ;;
first_dummy) echo 'HTTP 403: API rate limit exceeded for user ID 1. (https://api.github.com/graphql)' >&2; exit 1 ;;
*) echo 'To get started with GitHub CLI, please run:  gh auth login' >&2; exit 4 ;;
esac
case "$1 $2" in
"pr create") echo https://github.com/acme/rocket/pull/7 ;;
"pr view") echo '{"number":7,"state":"OPEN"}' ;;
*) echo '[]' ;;
esac
`)
	before := forgeGitHubTokenPool
	t.Cleanup(func() { SetGitHubTokenPool(before) })
	svc, dir := NewService(), t.TempDir()
	for name, run := range map[string]func(context.Context) error{
		"the pull request of a branch": func(ctx context.Context) error { _, err := svc.lookupGitHubPR(ctx, dir); return err },
		"the pull requests":            func(ctx context.Context) error { _, err := svc.ListGitHubPRs(ctx, dir, "open", 0); return err },
		"the checks":                   func(ctx context.Context) error { _, err := svc.PRChecks(ctx, dir, 7); return err },
		"the issues":                   func(ctx context.Context) error { _, err := svc.ListGitHubIssues(ctx, dir, "open", 5); return err },
		"a merge":                      func(ctx context.Context) error { return svc.MergePR(ctx, dir, 7) },
		"a new pull request": func(ctx context.Context) error {
			_, err := svc.CreatePR(ctx, dir, "Title", "", "", false)
			return err
		},
		"a request of the forge": func(ctx context.Context) error { _, err := runForgeCLI(ctx, dir, "gh", "api", "user"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			pool := githubtokens.New(memorySecrets{})
			for _, token := range []string{"first_dummy", "second_dummy"} {
				if _, err := pool.Add("", token); err != nil {
					t.Fatal(err)
				}
			}
			SetGitHubTokenPool(pool)
			if err := run(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
}

// Without a token of the pool that has requests left, the user reads what GitHub said to the sign-in of the host.
func TestAUsedUpPoolLeavesTheAnswerOfTheHost(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	fakeGHScript(t, `if [ -n "$GH_TOKEN" ]; then echo 'HTTP 403: API rate limit exceeded' >&2; exit 1; fi
echo 'no access to acme/rocket' >&2
exit 1
`)
	before := forgeGitHubTokenPool
	t.Cleanup(func() { SetGitHubTokenPool(before) })
	pool := githubtokens.New(memorySecrets{})
	for _, token := range []string{"first_dummy", "second_dummy"} {
		if _, err := pool.Add("", token); err != nil {
			t.Fatal(err)
		}
	}
	SetGitHubTokenPool(pool)
	if _, err := NewService().ListGitHubPRs(t.Context(), t.TempDir(), "open", 0); err == nil || !strings.Contains(err.Error(), "no access to acme/rocket") {
		t.Errorf("the error is %v", err)
	}
}

// The first token answers with the last of its requests, so the watch goes on with the second one instead of waiting for new requests of the first.
func TestAWatchDoesNotWaitWhileAnotherTokenHasRequests(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	fakeGHScript(t, `case "$GH_TOKEN" in
second_dummy) left=4000 ;;
first_dummy) left=0; [ -e "$0.used" ] && { echo 'gh: API rate limit exceeded for user ID 1. (HTTP 403)' >&2; exit 1; }; touch "$0.used" ;;
esac
printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: %s\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n' "$left"
echo '{"data":{"repository":{"pullRequest":{"number":7,"title":"'"$GH_TOKEN"'","state":"OPEN","headRefOid":"abc"}}}}'
`)
	before := forgeGitHubTokenPool
	t.Cleanup(func() { SetGitHubTokenPool(before) })
	pool := githubtokens.New(memorySecrets{})
	read := func() (protocol.ChangeRequestSnapshot, error) {
		return NewService().ReadGitHubChangeRequest(t.Context(), "https://github.com/acme/shop/pull/7")
	}
	add := func(token string) {
		if _, err := pool.Add("", token); err != nil {
			t.Fatal(err)
		}
	}
	SetGitHubTokenPool(pool)
	add("first_dummy")
	add("second_dummy")
	for _, want := range []string{"first_dummy", "second_dummy"} {
		if snap, err := read(); err != nil || snap.Title != want {
			t.Fatalf("read with %q, %v; want %q and no pause", snap.Title, err, want)
		}
	}
}
