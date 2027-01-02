//go:build !js && !windows

package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeStates puts a gh on the PATH that answers about pull requests of acme/app from states, by number; one without a state is not found. The function returns how often it was asked, and what.
func fakeStates(t *testing.T, states map[int]string) (asked func() (int, string), set func(body string)) {
	t.Helper()
	git.SetGitHubTokenPool(nil)
	dir := t.TempDir()
	calls, script := filepath.Join(dir, "calls"), filepath.Join(dir, "gh")
	var say strings.Builder
	for n, state := range states {
		fmt.Fprintf(&say, "%d) printf '%%s\"p%%s\":{\"pullRequest\":{\"title\":\"Change %d\",\"state\":\"%s\",\"mergeCommit\":{\"oid\":\"c%d\"}}}' \"$sep\" \"$i\" ;;\n", n, n, state, n)
	}
	set = func(body string) {
		t.Helper()
		if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$*\" | tr '\\n' ' ' >> '"+calls+"'\necho >> '"+calls+"'\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	set(`printf 'HTTP/2.0 200 OK\r\nX-Ratelimit-Remaining: 4000\r\n\r\n{"data":{'
i=0; sep=
for n in $(echo "$*" | sed -n 's/.*pullRequest(number: \([0-9]*\)).*/\1/p'); do
case $n in
` + say.String() + `*) printf '%s"p%s":{"pullRequest":null}' "$sep" "$i" ;;
esac
i=$((i+1)); sep=,
done
printf '}}'
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() (int, string) {
		b, _ := os.ReadFile(calls)
		return strings.Count(string(b), "graphql"), string(b)
	}, set
}

func linkedPull(n int, state string) protocol.TaskPullRequest {
	return protocol.TaskPullRequest{URL: fmt.Sprintf("https://github.com/acme/app/pull/%d", n), Number: n, State: state}
}

func TestPullRequestsOfAGoneHostKeepUp(t *testing.T) {
	asked, _ := fakeStates(t, map[int]string{1: "MERGED", 2: "CLOSED", 3: "OPEN", 5: "MERGED", 9: "MERGED"})
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	now := time.Now().UTC()
	at := now.Add(-48 * time.Hour)
	copied := []protocol.TaskRecord{
		{ID: "merged", Status: protocol.TaskArchived, Outcome: protocol.TaskFailed, Failure: "out of quota", PullRequests: []protocol.TaskPullRequest{linkedPull(1, "open")}},
		{ID: "half", Status: protocol.TaskArchived, Outcome: protocol.TaskFailed, PullRequests: []protocol.TaskPullRequest{linkedPull(1, "open"), linkedPull(3, "open")}},
		{ID: "closed", Status: protocol.TaskDone, Outcome: protocol.TaskDone, PullRequests: []protocol.TaskPullRequest{linkedPull(2, "open")}},
		{ID: "unknown", Status: protocol.TaskDone, Outcome: protocol.TaskDone, PullRequests: []protocol.TaskPullRequest{linkedPull(4, "open")}},
		{ID: "failed", Status: protocol.TaskFailed, Outcome: protocol.TaskFailed, Failure: "crashed", PullRequests: []protocol.TaskPullRequest{linkedPull(5, "open")}},
		{ID: "ended", Status: protocol.TaskDone, Outcome: protocol.TaskDone, PullRequests: []protocol.TaskPullRequest{linkedPull(6, "merged"), linkedPull(7, "closed")}},
		{ID: "copy", Status: protocol.TaskDone, Outcome: protocol.TaskDone, PullRequests: []protocol.TaskPullRequest{linkedPull(6, "open")}},
		{ID: "away", Status: protocol.TaskDone, Outcome: protocol.TaskDone, PullRequests: []protocol.TaskPullRequest{linkedPull(9, "open")}},
	}
	for i, r := range copied {
		r.SessionID, r.HostName, r.DispatchedBy, r.CreatedAt, r.UpdatedAt, r.FinishedAt = "se-"+r.ID, "node", protocol.TaskDispatcher{Kind: string(protocol.ProvenanceCLI)}, at, at, &at
		if r.ID != "away" {
			r.PutOnBoard(at)
		}
		if err := d.store.CopyTaskRecords("srv-gone", []protocol.TaskRecord{r}, []int64{int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	written, err := d.tasks.create(protocol.TaskCreateRequest{Title: "Linked by hand", Column: protocol.TaskColumnToDo, PullRequests: []string{"https://github.com/acme/app/pull/5"}, By: "QA"})
	if err != nil {
		t.Fatal(err)
	}
	if r := ledgerTask(t, d, "merged"); r.Attention() != protocol.TaskAttentionFailed {
		t.Fatalf("before the first look: %+v", r)
	}

	d.tasks.readLinks(now)
	check := func(when string) {
		t.Helper()
		for id, want := range map[string]struct{ state, failure, attention string }{
			"merged": {"merged", "", ""}, "half": {"merged", "", protocol.TaskAttentionFailed}, "closed": {"closed", "", ""}, "unknown": {"open", protocol.ForgeFailureNotFound, ""},
			"failed": {"merged", "", ""}, "ended": {"merged", "", ""}, "copy": {"merged", "", ""}, written.ID: {"merged", "", ""},
			// Not on the board, so nobody asks for it.
			"away": {"open", "", ""},
		} {
			r := ledgerTask(t, d, id)
			if p := r.PullRequests[0]; p.State != want.state || p.Failure != want.failure || r.Attention() != want.attention {
				t.Errorf("%s: %s is %+v, needs somebody because it %q", when, id, p, r.Attention())
			}
		}
		if r := ledgerTask(t, d, "merged"); r.Outcome != protocol.TaskDone || r.Failure != "out of quota" || r.PullRequests[0].MergeCommit != "c1" || r.PullRequests[0].Title != "Change 1" {
			t.Errorf("%s: the merged one is %+v", when, r)
		}
		if r := ledgerTask(t, d, "half"); r.Outcome != protocol.TaskFailed || r.PullRequests[1].State != "open" {
			t.Errorf("%s: one with an open pull request is %+v", when, r)
		}
	}
	check("after a look")
	n, said := asked()
	if n != 1 {
		t.Errorf("one look took %d requests", n)
	}
	for _, other := range []string{"number: 6)", "number: 7)", "number: 9)"} {
		if strings.Contains(said, other) {
			t.Errorf("it asked about %s, which it knows or nobody shows", other)
		}
	}
	// What was merged or just seen closed is not asked about again.
	d.tasks.readLinks(now.Add(taskLinkInterval))
	_, both := asked()
	again := strings.TrimPrefix(both, said)
	if !strings.Contains(again, "number: 3)") || !strings.Contains(again, "number: 4)") || strings.Contains(again, "number: 1)") || strings.Contains(again, "number: 2)") || strings.Contains(again, "number: 5)") {
		t.Errorf("the second look asked %s", again)
	}

	d.Close()
	d = startMockDaemon(t, home, "127.0.0.1:0")
	check("after a restart")
	// The host is back and has not seen the merge yet.
	r := copied[0]
	r.SessionID, r.CreatedAt, r.UpdatedAt = "se-merged", at, now
	if err := d.store.CopyTaskRecords("srv-gone", []protocol.TaskRecord{r}, []int64{100}); err != nil {
		t.Fatal(err)
	}
	if r := ledgerTask(t, d, "merged"); r.PullRequests[0].State != "merged" {
		t.Errorf("the host took the merge back: %+v", r.PullRequests[0])
	}
}

// A limit says nothing about a pull request, and is not asked against. Another failure is said on the card, with the state from before.
func TestPullRequestsWaitForTheForge(t *testing.T) {
	asked, set := fakeStates(t, map[int]string{1: "OPEN"})
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	task, err := d.tasks.create(protocol.TaskCreateRequest{Title: "Linked by hand", Column: protocol.TaskColumnToDo, PullRequests: []string{"https://github.com/acme/app/pull/1"}, By: "QA"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	look := func(what string, at time.Time, calls int, state, failure string) {
		t.Helper()
		before, _ := asked()
		d.tasks.readLinks(at)
		after, _ := asked()
		if p := ledgerTask(t, d, task.ID).PullRequests[0]; after-before != calls || p.State != state || p.Failure != failure {
			t.Errorf("%s: %d requests, %+v", what, after-before, p)
		}
	}
	look("first", now, 1, "open", "")
	set(`printf 'HTTP/2.0 403 Forbidden\r\nRetry-After: 600\r\n\r\n{"message":"rate limit"}'; exit 1`)
	look("limited", now.Add(5*time.Minute), 1, "open", "")
	look("while it waits", now.Add(6*time.Minute), 0, "open", "")
	set(`echo "error connecting to api.github.com" >&2; exit 1`)
	look("no answer", now.Add(20*time.Minute), 1, "open", protocol.ForgeFailureError)
	look("soon after", now.Add(25*time.Minute), 0, "open", protocol.ForgeFailureError)
	set(`printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"p0":{"pullRequest":{"title":"Change 1","state":"MERGED"}}}}'`)
	look("back", now.Add(3*time.Hour), 1, "merged", "")
	look("at the end", now.Add(6*time.Hour), 0, "merged", "")
}
