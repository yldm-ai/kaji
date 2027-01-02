//go:build !js

package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A question on a host that is away leaves the lists of what waits for an answer. Its task ends once the host is removed, or when somebody puts it away, and is as the host says when that comes back.
func TestTasksOfALostHostEnd(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	home := t.TempDir()
	a := startMockDaemon(t, home, "127.0.0.1:0")
	addr := a.Addr()
	online := addControlHost(t, center, cl, "alpha", a)
	asks, done := runTurn(t, a, "ask me a question"), runTurn(t, a, "hello")
	here := runTurn(t, center, "ask me a question")
	waitTask(t, center, done, "the end of the other task", hasStatus(protocol.TaskDone))
	for _, id := range []string{asks, here} {
		waitTask(t, center, id, "the question", func(r protocol.TaskRecord) bool {
			return r.Status == protocol.TaskNeedsInput && len(r.Needs) == 1
		})
	}
	waiting := func(what string, outOfReach int, want ...string) {
		t.Helper()
		res, err := cl.ListTasks(t.Context(), protocol.TaskListRequest{Statuses: []string{protocol.TaskNeedsInput}})
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, r := range res.Tasks {
			got = append(got, r.SessionID)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || res.Total != len(want) || res.OutOfReach != outOfReach {
			t.Errorf("%s: the list has %v of %d and %d out of reach, want %v and %d", what, got, res.Total, res.OutOfReach, want, outOfReach)
		}
		l := center.tasks.summary(time.Now())
		if l.Counts[protocol.TaskNeedsInput] != len(want) || l.OutOfReach != outOfReach || l.Open() != len(want)+outOfReach || l.Total != 3 {
			t.Errorf("%s: counts %v, %d out of reach", what, l.Counts, l.OutOfReach)
		}
	}
	waiting("online", 0, asks, here)

	a.Close()
	waitFor(t, 15*time.Second, "alpha to go offline", func() bool { return !online() })
	waitTask(t, center, asks, "the offline mark", func(r protocol.TaskRecord) bool { return r.HostOffline })
	waiting("offline", 1, here)
	if res, err := cl.ListTasks(t.Context(), protocol.TaskListRequest{Statuses: []string{protocol.TaskNeedsInput}, Hosts: []string{"alpha"}}); err != nil || len(res.Tasks) != 1 || res.Tasks[0].SessionID != asks {
		t.Errorf("of alpha: %+v, %v", res, err)
	}
	digest, err := cl.ControlDigest(t.Context(), false)
	if err != nil || len(digest.NeedsInput) != 1 || digest.NeedsInput[0].Session.ID != here {
		t.Errorf("the digest has %+v, %v", digest.NeedsInput, err)
	}
	// A computer that sleeps comes back with its question, however long it takes.
	center.tasks.settleLost(time.Now().Add(1000 * time.Hour))
	waiting("asleep", 1, here)

	r, err := cl.ArchiveTask(t.Context(), asks)
	if err != nil || r.Status != protocol.TaskArchived || r.Outcome != protocol.TaskFailed || !strings.Contains(r.Failure, "alpha was out of reach; it waited for: ") {
		t.Fatalf("put away: %+v, %v", r, err)
	}
	waiting("put away", 0, here)

	// The host has not changed the record of the other task meanwhile, so only reading all of them again undoes what was written here.
	a = startMockDaemon(t, home, addr)
	back := waitTask(t, center, asks, "the task as the host has it", func(r protocol.TaskRecord) bool {
		return !r.HostOffline && !slices.Contains(taskEvents(r), protocol.TaskEventHostLost+":"+protocol.TaskArchived)
	})
	if own := ledgerTask(t, a, asks); back.Status == protocol.TaskArchived || own.Status == protocol.TaskArchived {
		t.Errorf("alpha is back, but the task is %s here and %s there", back.Status, own.Status)
	}

	again := runTurn(t, a, "ask me a question")
	waitTask(t, center, again, "the next question", hasStatus(protocol.TaskNeedsInput))
	hosts, err := cl.ListHubHosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if err := cl.RemoveHubHost(t.Context(), h.ID); err != nil {
			t.Fatal(err)
		}
	}
	waitTask(t, center, again, "the removal", func(r protocol.TaskRecord) bool { return r.HostOffline })
	center.tasks.settleLost(time.Now())
	r = ledgerTask(t, center, again)
	if r.Status != protocol.TaskArchived || r.Outcome != protocol.TaskFailed || r.FinishedAt == nil || !strings.Contains(r.Failure, "is gone") || len(r.Needs) != 0 {
		t.Errorf("after the removal: %+v", r)
	}
	if ev := r.History[len(r.History)-1]; ev.Type != protocol.TaskEventHostLost || ev.Detail != r.Failure {
		t.Errorf("event %+v", ev)
	}
	if r := ledgerTask(t, center, done); r.Status != protocol.TaskDone {
		t.Errorf("a task that had ended is %+v", r)
	}
	if r := ledgerTask(t, center, here); r.Status != protocol.TaskNeedsInput {
		t.Errorf("the question here is %+v", r)
	}
	if r, err := cl.ArchiveTask(t.Context(), done); err != nil || r.Status != protocol.TaskArchived || r.Outcome != protocol.TaskDone || r.Failure != "" || r.OnBoard() {
		t.Errorf("one that had ended, put away: %+v, %v", r, err)
	}
}

// Records that an earlier version left behind end as well, those that only the dispatching daemon knows included. Merged work counts as done, and overdue failed tasks on lost hosts archive after archive_failed_after while preserving their original failure reason.
func TestTasksLeftByLostHostsEnd(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	now := time.Now().UTC()
	at := now.Add(-48 * time.Hour)
	recent := now.Add(-30 * time.Minute)
	pr := func(state string) protocol.TaskPullRequest { return protocol.TaskPullRequest{URL: state, State: state} }
	for i, r := range []protocol.TaskRecord{
		{ID: "waits", Status: protocol.TaskNeedsInput, CreatedAt: at, UpdatedAt: at},
		{ID: "runs", Status: protocol.TaskRunning, PullRequests: []protocol.TaskPullRequest{pr("merged"), pr("open")}, CreatedAt: at, UpdatedAt: at},
		{ID: "planned", Status: protocol.TaskPlanned, CreatedAt: at, UpdatedAt: at},
		{ID: "merged", Status: protocol.TaskNeedsInput, PullRequests: []protocol.TaskPullRequest{pr("closed"), pr("merged")}, CreatedAt: at, UpdatedAt: at},
		{ID: "done", Status: protocol.TaskDone, Outcome: protocol.TaskDone, CreatedAt: at, UpdatedAt: at},
		{ID: "failed", Status: protocol.TaskFailed, Failure: "out of quota", CreatedAt: at, UpdatedAt: at},
		{ID: "failed-recent", Status: protocol.TaskFailed, Failure: "rate limit", CreatedAt: recent, UpdatedAt: recent},
	} {
		r.SessionID, r.HostName = "se-"+r.ID, "node"
		if err := d.store.CopyTaskRecords("srv-gone", []protocol.TaskRecord{r}, []int64{int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.tasks.save(protocol.TaskRecord{ID: "sent", SessionID: "se-far", ContinuedOn: "srv-gone", Status: protocol.TaskRunning, CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	d.tasks.settleLost(now)
	for id, want := range map[string][2]string{
		"waits":         {protocol.TaskArchived, protocol.TaskFailed},
		"runs":          {protocol.TaskArchived, protocol.TaskFailed},
		"planned":       {protocol.TaskPlanned, ""},
		"merged":        {protocol.TaskArchived, protocol.TaskDone},
		"done":          {protocol.TaskDone, protocol.TaskDone},
		"failed":        {protocol.TaskArchived, protocol.TaskFailed},
		"failed-recent": {protocol.TaskFailed, ""},
		"sent":          {protocol.TaskArchived, protocol.TaskFailed},
	} {
		r := ledgerTask(t, d, id)
		if r.Status != want[0] || r.Outcome != want[1] || (r.Failure == "") != (id == "merged" || id == "done" || id == "planned") {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if r := ledgerTask(t, d, "failed"); r.Failure != "out of quota" {
		t.Errorf("failed record lost original failure reason: %q", r.Failure)
	}

	// With archive_failed_after=off, lost-host failed tasks are not auto-archived.
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFailedAfter = "off" }); err != nil {
		t.Fatal(err)
	}
	d.tasks.settleLost(now.Add(100 * time.Hour))
	if r := ledgerTask(t, d, "failed-recent"); r.Status != protocol.TaskFailed {
		t.Errorf("with archive_failed_after=off, failed-recent became %+v", r)
	}

	// Once re-enabled and past archive_failed_after, the previously recent failed task archives.
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFailedAfter = "2h" }); err != nil {
		t.Fatal(err)
	}
	d.tasks.settleLost(now.Add(3 * time.Hour))
	if r := ledgerTask(t, d, "failed-recent"); r.Status != protocol.TaskArchived || r.Outcome != protocol.TaskFailed || r.Failure != "rate limit" {
		t.Errorf("after archive_failed_after, failed-recent = %+v", r)
	}
}
