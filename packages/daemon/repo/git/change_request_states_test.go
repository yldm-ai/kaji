//go:build !js && !windows

package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func statesRefs(t *testing.T, urls ...string) []protocol.ChangeRequestRef {
	t.Helper()
	before := currentGitHubTokenPool()
	SetGitHubTokenPool(nil)
	t.Cleanup(func() { SetGitHubTokenPool(before) })
	var refs []protocol.ChangeRequestRef
	for _, u := range urls {
		ref, ok := protocol.ParseChangeRequestURL(u)
		if !ok {
			t.Fatalf("%s is no pull request", u)
		}
		refs = append(refs, ref)
	}
	return refs
}

// One request tells of pull requests in several repositories, and one that is missing does not hide the others, although gh fails then.
func TestGitHubStatesInOneRequest(t *testing.T) {
	refs := statesRefs(t, "https://github.com/acme/shop/pull/7", "https://github.com/acme/web/pull/8", "https://github.com/acme/shop/pull/9", "https://github.com/acme/gone/pull/1")
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CALLS", calls)
	fakeGHScript(t, `
echo "$*" >> "$CALLS"
echo "----" >> "$CALLS"
printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: 4990\r\n\r\n'
cat <<'JSON'
{"data":{"p0":{"pullRequest":{"title":"Merged one","state":"MERGED","mergeCommit":{"oid":"abc"},"statusCheckRollup":{"state":"SUCCESS"}}},
"p1":{"pullRequest":{"title":"Open one","state":"OPEN","mergeCommit":null,"statusCheckRollup":null}},
"p2":{"pullRequest":null},"p3":null},
"errors":[{"type":"NOT_FOUND","path":["p2","pullRequest"],"message":"Could not resolve to a PullRequest with the number of 9."},{"type":"NOT_FOUND","path":["p3"],"message":"Could not resolve to a Repository with the name 'acme/gone'."}]}
JSON
echo "gh: Could not resolve to a PullRequest with the number of 9." >&2
exit 1
`)
	got, err := NewService().ReadGitHubStates(t.Context(), "github.com", refs)
	if err != nil {
		t.Fatal(err)
	}
	if s := got[refs[0].URL]; s != (GitHubState{State: "merged", Title: "Merged one", ChecksState: "passed", MergeCommit: "abc"}) {
		t.Errorf("the merged one is %+v", s)
	}
	if s := got[refs[1].URL]; s != (GitHubState{State: "open", Title: "Open one", ChecksState: "neutral"}) {
		t.Errorf("the open one is %+v", s)
	}
	for _, ref := range refs[2:] {
		if s := got[ref.URL]; s.State != "" || ClassifyForgeError(s.Err) != protocol.ForgeFailureNotFound {
			t.Errorf("%s is %+v", ref.URL, s)
		}
	}
	asked, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(asked), "----"); n != 1 || !strings.Contains(string(asked), `p1: repository(owner: "acme", name: "web") { pullRequest(number: 8)`) {
		t.Errorf("gh was called %d times:\n%s", n, asked)
	}
}

func TestGitHubStatesUnderALimit(t *testing.T) {
	refs := statesRefs(t, "https://github.com/acme/shop/pull/7")
	for name, answer := range map[string]string{
		"refused": `printf 'HTTP/2.0 403 Forbidden\r\nRetry-After: 60\r\n\r\n{"message":"secondary rate limit"}'; exit 1`,
		"spent":   `printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}'; exit 1`,
	} {
		t.Run(name, func(t *testing.T) {
			fakeGHScript(t, answer)
			got, err := NewService().ReadGitHubStates(t.Context(), "github.com", refs)
			if rl, ok := errors.AsType[*RateLimitError](err); !ok || rl.ResetAt.IsZero() || got != nil {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
	t.Run("last request", func(t *testing.T) {
		fakeGHScript(t, `printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n{"data":{"p0":{"pullRequest":{"title":"x","state":"CLOSED"}}}}'`)
		got, err := NewService().ReadGitHubStates(t.Context(), "github.com", refs)
		if _, ok := errors.AsType[*RateLimitError](err); !ok || got[refs[0].URL].State != "closed" {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("signed out", func(t *testing.T) {
		fakeGHScript(t, `echo "To get started with GitHub CLI, please run:  gh auth login" >&2; exit 4`)
		if got, err := NewService().ReadGitHubStates(t.Context(), "github.com", refs); ClassifyForgeError(err) != protocol.ForgeFailureNotAuthenticated || got != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}
