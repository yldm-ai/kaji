//go:build !js

package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/repo/githubtokens"
)

func newGitHubRemoteRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")
	run("remote", "add", "origin", "https://github.com/acme/shop.git")
	if branch != "" && branch != "main" {
		run("checkout", "-b", branch)
	}
	return dir
}

func TestGraphQLRateLimitFallsBackToRESTAcrossGitHubReads(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	SetGitHubTokenPool(nil)
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	repo := newGitHubRemoteRepo(t, "feat/rest")

	fakeGHScript(t, `
include=0
endpoint=""
if [ "$1" = "api" ]; then
  shift
  while [ $# -gt 0 ]; do
    case "$1" in
      --include) include=1; shift ;;
      --hostname|-X|--method|-H|--header|-f|-F|--field|--raw-field|--input|-q|--jq|-t|--template|--cache) shift 2 ;;
      -*) shift ;;
      *) if [ -z "$endpoint" ]; then endpoint="$1"; fi; shift ;;
    esac
  done
  if [ "$endpoint" = "graphql" ]; then
    if [ "$include" = "1" ]; then
      printf 'HTTP/2.0 403 Forbidden\r\nX-Ratelimit-Resource: graphql\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n{"message":"API rate limit exceeded for user ID 1."}\n'
    fi
    echo 'gh: API rate limit exceeded for user ID 1. (HTTP 403)' >&2
    exit 1
  fi
  if [ "$include" = "1" ]; then
    printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Resource: core\r\nX-Ratelimit-Remaining: 4999\r\n\r\n'
  fi
  case "$endpoint" in
    repos/acme/shop/pulls\?*state=open*)
      echo '[{"number":7,"title":"REST open PR","body":"body7","state":"open","html_url":"https://github.com/acme/shop/pull/7","draft":false,"updated_at":"2026-12-31T10:00:00Z","user":{"login":"alice"},"head":{"ref":"feat/rest","sha":"abc123"},"base":{"ref":"main"}}]'
      ;;
    repos/acme/shop/pulls\?*state=closed*)
      echo '[{"number":5,"title":"Merged PR","state":"closed","merged_at":"2026-12-30T10:00:00Z","html_url":"https://github.com/acme/shop/pull/5","user":{"login":"bob"},"head":{"ref":"feat/old","sha":"def456"},"base":{"ref":"main"}},{"number":6,"title":"Closed unmerged","state":"closed","html_url":"https://github.com/acme/shop/pull/6","user":{"login":"bob"},"head":{"ref":"feat/closed","sha":"999"},"base":{"ref":"main"}}]'
      ;;
    repos/acme/shop/pulls\?*head=*)
      echo '[{"number":7,"title":"REST open PR","body":"body7","state":"open","html_url":"https://github.com/acme/shop/pull/7","draft":false,"updated_at":"2026-12-31T10:00:00Z","user":{"login":"alice"},"head":{"ref":"feat/rest","sha":"abc123"},"base":{"ref":"main"}}]'
      ;;
    repos/acme/shop/pulls/7)
      echo '{"number":7,"title":"REST open PR","body":"body7","state":"open","html_url":"https://github.com/acme/shop/pull/7","draft":false,"mergeable":true,"mergeable_state":"clean","additions":12,"deletions":3,"changed_files":2,"updated_at":"2026-12-31T10:00:00Z","user":{"login":"alice"},"head":{"ref":"feat/rest","sha":"abc123","user":{"login":"forker"},"repo":{"full_name":"forker/shop","clone_url":"https://github.com/forker/shop.git","ssh_url":"git@github.com:forker/shop.git"}},"base":{"ref":"main","repo":{"full_name":"acme/shop"}}}'
      ;;
    repos/acme/shop/commits/abc123/check-runs*)
      echo '{"check_runs":[{"id":101,"node_id":"CR_1","name":"unit","status":"completed","conclusion":"success","details_url":"https://github.com/acme/shop/runs/101"}]}'
      ;;
    repos/acme/shop/commits/abc123/status*)
      echo '{"statuses":[{"id":202,"node_id":"SC_1","context":"lint","state":"success","target_url":"https://ci.example.com/202"}]}'
      ;;
    repos/acme/shop/issues/7/comments*)
      echo '[{"id":301,"node_id":"IC_1","body":"looks good","html_url":"https://github.com/acme/shop/pull/7#issuecomment-301","created_at":"2026-12-31T10:05:00Z","user":{"login":"bob"}}]'
      ;;
    repos/acme/shop/pulls/7/reviews*)
      echo '[{"id":401,"node_id":"PRR_1","body":"approved!","state":"APPROVED","author_association":"MEMBER","html_url":"https://github.com/acme/shop/pull/7#pullrequestreview-401","submitted_at":"2026-12-31T10:06:00Z","user":{"login":"carol"}}]'
      ;;
    repos/acme/shop/pulls/7/comments*)
      echo '[{"id":501,"node_id":"PRRC_1","body":"nit here","path":"main.go","line":42,"html_url":"https://github.com/acme/shop/pull/7#discussion_r501","pull_request_review_id":401,"created_at":"2026-12-31T10:06:00Z","user":{"login":"carol"}}]'
      ;;
    repos/acme/shop/issues\?*)
      echo '[{"number":12,"title":"Bug twelve","body":"details","state":"open","html_url":"https://github.com/acme/shop/issues/12","updated_at":"2026-12-31T10:00:00Z","user":{"login":"dave"},"labels":[{"name":"bug"}]},{"number":7,"title":"PR in issues list","state":"open","pull_request":{"url":"https://api.github.com/repos/acme/shop/pulls/7"}}]'
      ;;
    repos/acme/shop/issues/12)
      echo '{"number":12,"title":"Bug twelve","body":"details","state":"open","html_url":"https://github.com/acme/shop/issues/12","updated_at":"2026-12-31T10:00:00Z","user":{"login":"dave"},"labels":[{"name":"bug"}]}'
      ;;
    *)
      echo "unexpected REST endpoint: $endpoint" >&2
      exit 1
      ;;
  esac
  exit 0
fi

echo 'GraphQL: API rate limit already exceeded for user ID 1.' >&2
exit 1
`)

	svc := NewService()
	ctx := t.Context()

	openPRs, err := svc.ListGitHubPRs(ctx, repo, "open", 10)
	if err != nil || len(openPRs) != 1 || openPRs[0].Number != 7 || openPRs[0].Title != "REST open PR" {
		t.Fatalf("ListGitHubPRs(open) = %+v, %v", openPRs, err)
	}

	mergedPRs, err := svc.ListGitHubPRs(ctx, repo, "merged", 10)
	if err != nil || len(mergedPRs) != 1 || mergedPRs[0].Number != 5 || mergedPRs[0].State != "merged" {
		t.Fatalf("ListGitHubPRs(merged) = %+v, %v", mergedPRs, err)
	}

	curPR, err := svc.lookupGitHubPR(ctx, repo)
	if err != nil || curPR == nil || curPR.Number != 7 || len(curPR.Checks) != 2 {
		t.Fatalf("lookupGitHubPR = %+v, %v", curPR, err)
	}

	checkoutPR, err := svc.PullRequestForCheckout(ctx, repo)
	if err != nil || checkoutPR == nil || checkoutPR.Number != 7 {
		t.Fatalf("PullRequestForCheckout = %+v, %v", checkoutPR, err)
	}

	prChecks, err := svc.PRChecks(ctx, repo, 7)
	if err != nil || prChecks == nil || prChecks.Number != 7 || len(prChecks.Checks) != 2 || prChecks.ReviewDecision != "approved" {
		t.Fatalf("PRChecks = %+v, %v", prChecks, err)
	}

	target, err := svc.PRCheckoutTarget(ctx, repo, 7)
	if err != nil || target.Number != 7 || !target.IsCrossRepository || target.HeadOwner != "forker" || target.HeadRefName != "feat/rest" {
		t.Fatalf("PRCheckoutTarget = %+v, %v", target, err)
	}

	activity, err := svc.PRActivity(ctx, repo, 7)
	if err != nil || activity.Number != 7 || activity.ReviewDecision != "approved" || len(activity.Items) != 3 {
		t.Fatalf("PRActivity = %+v, %v", activity, err)
	}

	threads, err := (githubForge{svc: svc}).ReviewThreads(ctx, repo, 7)
	if err != nil || len(threads) != 1 || threads[0].Path != "main.go" || threads[0].Line != 42 {
		t.Fatalf("ReviewThreads = %+v, %v", threads, err)
	}

	timeline, err := svc.PRTimeline(ctx, repo, 7)
	if err != nil || len(timeline) != 2 || timeline[0].Kind != "comment" || timeline[1].Kind != "review" {
		t.Fatalf("PRTimeline = %+v, %v", timeline, err)
	}

	issues, err := svc.ListGitHubIssues(ctx, repo, "open", 10)
	if err != nil || len(issues) != 1 || issues[0].Number != 12 || issues[0].Title != "Bug twelve" {
		t.Fatalf("ListGitHubIssues = %+v, %v", issues, err)
	}

	issue, err := (githubForge{svc: svc}).GetIssue(ctx, repo, 12)
	if err != nil || issue == nil || issue.Number != 12 || issue.Title != "Bug twelve" {
		t.Fatalf("GetIssue = %+v, %v", issue, err)
	}

	snap, err := svc.ReadGitHubChangeRequest(ctx, "https://github.com/acme/shop/pull/7")
	if err != nil || snap.Title != "REST open PR" || snap.ChecksState != "passed" || snap.ReviewDecision != "APPROVED" || len(snap.Activity) != 3 {
		t.Fatalf("ReadGitHubChangeRequest = %+v, %v", snap, err)
	}
}

func TestReadGitHubChangeRequestHTTP200GraphQLRateLimitedFallsBackToREST(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	SetGitHubTokenPool(nil)
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	fakeGHScript(t, `
if [ "$1" = "api" ] && [ "$2" = "graphql" ]; then
  printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Resource: graphql\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n{"errors":[{"type":"RATE_LIMITED","message":"API rate limit already exceeded for user ID 1."}]}\n'
  exit 0
fi
if [ "$1" = "api" ] && [ "$2" = "--include" ]; then
  printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Resource: core\r\nX-Ratelimit-Remaining: 4990\r\n\r\n{"number":7,"title":"Recovered from 200 RATE_LIMITED","state":"open","head":{"ref":"f","sha":"abc"},"base":{"ref":"main"}}\n'
  exit 0
fi
case "$2" in
  repos/acme/shop/commits/abc/check-runs*) echo '{"check_runs":[]}' ;;
  repos/acme/shop/commits/abc/status*) echo '{"statuses":[]}' ;;
  *) echo '[]' ;;
esac
`)

	snap, err := NewService().ReadGitHubChangeRequest(t.Context(), "https://github.com/acme/shop/pull/7")
	if err != nil || snap.Title != "Recovered from 200 RATE_LIMITED" {
		t.Fatalf("ReadGitHubChangeRequest = %+v, %v", snap, err)
	}
}

// When all pool tokens exhaust GraphQL quota on a host with NO host gh login,
// REST fallback must still use pool tokens and rotate across them if one hits a REST limit.
func TestGraphQLPoolExhaustedStillUsesPoolTokensForRESTFallback(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	repo := newGitHubRemoteRepo(t, "feat/pool-rest")
	logFile := filepath.Join(t.TempDir(), "calls.log")

	fakeGHScript(t, fmt.Sprintf(`
printf '%%s|%%s\n' "${GH_TOKEN:-HOST}" "$*" >> %q
if [ -z "$GH_TOKEN" ]; then
  echo 'To get started with GitHub CLI, please run:  gh auth login' >&2
  exit 4
fi
if [ "$1" = "api" ]; then
  case "$*" in
    *graphql*)
      printf 'HTTP/2.0 403 Forbidden\r\nX-Ratelimit-Resource: graphql\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n'
      echo 'gh: API rate limit exceeded for user ID 1. (HTTP 403)' >&2
      exit 1
      ;;
  esac
  # REST call: tok_one is also REST-limited, tok_two has REST quota left.
  if [ "$GH_TOKEN" = "tok_one" ]; then
    printf 'HTTP/2.0 403 Forbidden\r\nX-Ratelimit-Resource: core\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n'
    echo 'gh: API rate limit exceeded for user ID 1. (HTTP 403)' >&2
    exit 1
  fi
  case "$*" in
    *--include*)
      printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Resource: core\r\nX-Ratelimit-Remaining: 4999\r\n\r\n{"number":7,"title":"Via pool REST tok_two","state":"open","head":{"ref":"feat/pool-rest","sha":"abc"},"base":{"ref":"main"}}\n'
      ;;
    *pulls\?*)
      echo '[{"number":7,"title":"Via pool REST tok_two","state":"open","html_url":"https://github.com/acme/shop/pull/7","user":{"login":"alice"},"head":{"ref":"feat/pool-rest","sha":"abc"},"base":{"ref":"main"}}]'
      ;;
    *check-runs*) echo '{"check_runs":[]}' ;;
    *status*) echo '{"statuses":[]}' ;;
    *) echo '[]' ;;
  esac
  exit 0
fi
echo 'GraphQL: API rate limit already exceeded for user ID 1.' >&2
exit 1
`, logFile))

	pool := githubtokens.New(memorySecrets{})
	if _, err := pool.Add("one", "tok_one"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Add("two", "tok_two"); err != nil {
		t.Fatal(err)
	}
	SetGitHubTokenPool(pool)

	svc := NewService()
	prs, err := svc.ListGitHubPRs(t.Context(), repo, "open", 10)
	if err != nil || len(prs) != 1 || prs[0].Title != "Via pool REST tok_two" {
		t.Fatalf("ListGitHubPRs = %+v, %v", prs, err)
	}
	snap, err := svc.ReadGitHubChangeRequest(t.Context(), "https://github.com/acme/shop/pull/7")
	if err != nil || snap.Title != "Via pool REST tok_two" {
		t.Fatalf("ReadGitHubChangeRequest = %+v, %v", snap, err)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	log := string(rawLog)
	if !strings.Contains(log, "tok_one|pr list") || !strings.Contains(log, "tok_two|pr list") {
		t.Fatalf("expected GraphQL rotation across tok_one and tok_two, got:\n%s", log)
	}
	if !strings.Contains(log, "tok_one|api repos/acme/shop/pulls") || !strings.Contains(log, "tok_two|api repos/acme/shop/pulls") {
		t.Fatalf("expected REST fallback to rotate across pool tokens tok_one -> tok_two, got:\n%s", log)
	}
}

func TestSingleTokenPoolFallsBackToHostLogin(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	fakeGHScript(t, `
if [ "$GH_TOKEN" = "solo_dummy" ]; then
  echo 'GraphQL: API rate limit already exceeded for user ID 1.' >&2
  exit 1
fi
echo '[{"number":9,"title":"From host login","state":"OPEN"}]'
`)

	pool := githubtokens.New(memorySecrets{})
	if _, err := pool.Add("solo", "solo_dummy"); err != nil {
		t.Fatal(err)
	}
	SetGitHubTokenPool(pool)

	prs, err := NewService().ListGitHubPRs(t.Context(), t.TempDir(), "open", 10)
	if err != nil || len(prs) != 1 || prs[0].Title != "From host login" {
		t.Fatalf("ListGitHubPRs = %+v, %v", prs, err)
	}
	list, err := pool.List()
	if err != nil || len(list) != 1 || list[0].LimitedUntil == nil {
		t.Fatalf("single token should be marked limited after fallback, got %+v, %v", list, err)
	}
}

func TestRotationPastEightTokens(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	fakeGHScript(t, `
if [ "$GH_TOKEN" = "tok_10" ]; then
  echo '[{"number":10,"title":"From token 10","state":"OPEN"}]'
  exit 0
fi
echo 'GraphQL: API rate limit already exceeded for user ID 1.' >&2
exit 1
`)

	pool := githubtokens.New(memorySecrets{})
	for i := 1; i <= 10; i++ {
		if _, err := pool.Add(fmt.Sprintf("t%d", i), fmt.Sprintf("tok_%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	SetGitHubTokenPool(pool)

	prs, err := NewService().ListGitHubPRs(t.Context(), t.TempDir(), "open", 10)
	if err != nil || len(prs) != 1 || prs[0].Number != 10 {
		t.Fatalf("ListGitHubPRs = %+v, %v", prs, err)
	}
}

func TestBothGraphQLAndRESTRateLimitedReturnsRateLimitError(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	SetGitHubTokenPool(nil)
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	repo := newGitHubRemoteRepo(t, "feat/both-limited")
	fakeGHScript(t, `
if [ "$1" = "api" ] && [ "$2" = "graphql" -o "$2" = "--include" ]; then
  printf 'HTTP/2.0 403 Forbidden\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4102444800\r\n\r\n{"message":"API rate limit exceeded"}\n'
fi
echo 'gh: API rate limit exceeded for user ID 1. (HTTP 403)' >&2
exit 1
`)

	svc := NewService()
	if _, err := svc.ReadGitHubChangeRequest(t.Context(), "https://github.com/acme/shop/pull/7"); err == nil {
		t.Fatal("expected RateLimitError from ReadGitHubChangeRequest")
	} else if _, ok := errors.AsType[*RateLimitError](err); !ok {
		t.Fatalf("expected *RateLimitError, got %T: %v", err, err)
	}

	if _, err := svc.PullRequestForCheckout(t.Context(), repo); err == nil {
		t.Fatal("expected RateLimitError from PullRequestForCheckout")
	} else if _, ok := errors.AsType[*RateLimitError](err); !ok {
		t.Fatalf("expected *RateLimitError, got %T: %v", err, err)
	}
}

// A failed check that could not be read must not make the commit look as if it had passed.
func TestRESTFallbackDoesNotPassACommitWhoseChecksCannotBeRead(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	before := forgeGitHubTokenPool
	SetGitHubTokenPool(nil)
	t.Cleanup(func() { SetGitHubTokenPool(before) })

	page := func(from, to int, conclusion string) string {
		runs := make([]string, 0, to-from)
		for i := from; i < to; i++ {
			runs = append(runs, fmt.Sprintf(`{"id":%d,"name":"job %d","status":"completed","conclusion":%q}`, i, i, conclusion))
		}
		return `{"check_runs":[` + strings.Join(runs, ",") + `]}`
	}
	script := func(pull, checks string) string {
		return `
case "$*" in
  *graphql*) printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: 0\r\n\r\n{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}\n' ;;
  *--include*) printf 'HTTP/2.0 200 OK\r\n\r\n` + pull + `\n' ;;
  *check-runs*) ` + checks + ` ;;
  */status*) echo '{"statuses":[{"id":1,"context":"lint","state":"success"}]}' ;;
  *) echo '[]' ;;
esac
`
	}
	const open = `{"number":7,"state":"open","merge_commit_sha":"tried","head":{"ref":"f","sha":"abc"},"base":{"ref":"main"}}`
	read := func() (string, string, error) {
		snap, err := NewService().ReadGitHubChangeRequest(t.Context(), "https://github.com/acme/shop/pull/7")
		return snap.ChecksState, snap.MergeCommit, err
	}

	fakeGHScript(t, script(open, `echo 'gh: Bad Gateway (HTTP 502)' >&2; exit 1`))
	if state, _, err := read(); err == nil {
		t.Errorf("checks that could not be read are %q, want an error", state)
	}

	fakeGHScript(t, script(open, `case "$*" in *page=1) echo '`+page(0, 100, "success")+`' ;; *) echo '`+page(100, 101, "failure")+`' ;; esac`))
	if state, merge, err := read(); err != nil || state != "failed" || merge != "" {
		t.Errorf("an open pull request with a failure on the second page: checks %q, merge commit %q, %v", state, merge, err)
	}

	merged := strings.Replace(open, `"state":"open"`, `"state":"closed","merged":true`, 1)
	fakeGHScript(t, script(merged, `echo '{"check_runs":[]}'`))
	if state, merge, err := read(); err != nil || state != "passed" || merge != "tried" {
		t.Errorf("a merged pull request: checks %q, merge commit %q, %v", state, merge, err)
	}
}
