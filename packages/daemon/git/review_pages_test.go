//go:build !js && !windows

package git

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// fakePagedGH answers for a pull request whose reviews come in two pages and whose review threads come in three, with two more pages of comments in the second one. Every answer about the pull request has the conversation.
func fakePagedGH(t *testing.T, header string) {
	t.Helper()
	page := func(reviews, threads string) string {
		return `{"data":{"repository":{"pullRequest":{"number":7,"state":"OPEN","headRefOid":"abc","comments":{"nodes":[{"id":"C1","createdAt":"2026-01-01T00:00:00Z"}]},"reviews":` + reviews + `,"reviewThreads":` + threads + `}}}}`
	}
	connection := func(node, cursor, more string) string {
		return `{"pageInfo":{"hasNextPage":` + more + `,"endCursor":` + cursor + `},"nodes":[` + node + `]}`
	}
	review := func(id string) string {
		return `{"id":"` + id + `","state":"COMMENTED","submittedAt":"2026-01-02T00:00:00Z"}`
	}
	comment := func(id string) string {
		return `{"id":"` + id + `","createdAt":"2026-01-03T00:00:00Z","publishedAt":"2026-01-03T00:00:00Z"}`
	}
	thread := func(id string) string {
		more, cursor := "false", "null"
		if id == "T2" {
			more, cursor = "true", `"c1"`
		}
		return `{"id":"` + id + `","isResolved":false,"comments":` + connection(comment(id+"-1"), cursor, more) + `}`
	}
	comments := func(id, cursor, more string) string {
		return `{"data":{"node":{"comments":` + connection(comment(id), cursor, more) + `}}}`
	}
	script := "#!/bin/sh\n[ \"$1 $2\" = 'repo view' ] && { echo '{\"owner\":{\"login\":\"acme\"},\"name\":\"shop\"}'; exit; }\n" +
		"case \"$*\" in *--include*) printf 'HTTP/2.0 200 OK\\r\\n" + header + "\\r\\n' ;; esac\n" +
		"case \"$*\" in\n" +
		"*thread=T2*commentsAfter=c1*) echo '" + comments("T2-2", `"c2"`, "true") + "' ;;\n" +
		"*thread=T2*commentsAfter=c2*) echo '" + comments("T2-3", `"c3"`, "false") + "' ;;\n" +
		"*reviewsAfter=r2*threadsAfter=t2*) echo '" + page(connection("", "null", "false"), connection(thread("T3"), `"t3"`, "false")) + "' ;;\n" +
		"*reviewsAfter=r1*threadsAfter=t1*) echo '" + page(connection(review("R2"), `"r2"`, "false"), connection(thread("T2"), `"t2"`, "true")) + "' ;;\n" +
		"*) echo '" + page(connection(review("R1"), `"r1"`, "true"), connection(thread("T1"), `"t1"`, "true")) + "' ;;\nesac\n"
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestWatchedPullRequestReadsEveryPageOfItsReviews(t *testing.T) {
	r := newTestRepo(t)
	fakePagedGH(t, "")
	snap, err := r.svc.ReadGitHubChangeRequest(r.ctx, "https://github.com/acme/shop/pull/7")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range snap.Activity {
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	if want := []string{"C1", "R1", "R2", "T1-1", "T2-1", "T2-2", "T2-3", "T3-1"}; snap.UnresolvedThreads != 3 || !slices.Equal(ids, want) {
		t.Errorf("%d unresolved threads and activity %v, want 3 and %v", snap.UnresolvedThreads, ids, want)
	}
}

// An unfinished read is no answer: fewer threads would look like threads that were resolved.
func TestWatchedPullRequestIsNotReadInPart(t *testing.T) {
	r := newTestRepo(t)
	fakePagedGH(t, `X-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4000000000\r\n`)
	snap, err := r.svc.ReadGitHubChangeRequest(r.ctx, "https://github.com/acme/shop/pull/7")
	if limited := new(RateLimitError); !errors.As(err, &limited) || snap.State != "" {
		t.Errorf("snapshot %+v, %v; want none and the limit", snap, err)
	}
}

// The quota ends with the answer about the pull request, before the rest of a thread was read.
func TestWatchedPullRequestIsNotReadWithPartOfAThread(t *testing.T) {
	r := newTestRepo(t)
	bin := t.TempDir()
	script := `#!/bin/sh
printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 4000000000\r\n\r\n'
echo '{"data":{"repository":{"pullRequest":{"number":7,"state":"OPEN","reviewThreads":{"nodes":[{"id":"T1","comments":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[{"id":"T1-1","publishedAt":"2026-01-03T00:00:00Z"}]}}]}}}}}'
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	snap, err := r.svc.ReadGitHubChangeRequest(r.ctx, "https://github.com/acme/shop/pull/7")
	if limited := new(RateLimitError); !errors.As(err, &limited) || snap.State != "" {
		t.Errorf("snapshot %+v, %v; want none and the limit", snap, err)
	}
}

func TestPullRequestActivityHasEveryPageOfItsReviews(t *testing.T) {
	r := newTestRepo(t)
	r.git("remote", "add", "origin", "https://github.com/acme/shop.git")
	fakePagedGH(t, "")
	tl, err := r.svc.PRActivity(r.ctx, r.dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range tl.Items {
		ids = append(ids, it.ID)
		if it.Kind == "review_comment" && it.ThreadID != it.ID[:2] {
			t.Errorf("comment %s is in thread %q", it.ID, it.ThreadID)
		}
	}
	if want := []string{"C1", "R1", "R2", "T1-1", "T2-1", "T2-2", "T2-3", "T3-1"}; !slices.Equal(ids, want) || tl.Items[0].Kind != "comment" {
		t.Errorf("items %v, want %v", ids, want)
	}
}

func TestSwarmBaseHasNoLogin(t *testing.T) {
	r := newTestRepo(t)
	r.git("remote", "add", "origin", "https://mona:secret@example.com/acme/shop.git")
	base, err := r.svc.SwarmBase(r.ctx, r.dir)
	if err != nil || base.RemoteURL != "https://example.com/acme/shop.git" {
		t.Errorf("remote %q, %v", base.RemoteURL, err)
	}
}
