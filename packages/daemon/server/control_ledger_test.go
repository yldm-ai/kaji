//go:build !js

package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Work that nobody registered is in the digest and the status with the hosts it runs on, as in the ledger, while the list of registered tasks stays empty.
func TestControlDigestHasTheTaskLedger(t *testing.T) {
	center, cl, events := startControlCenter(t, "[host.offline]")
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", host)
	here, waits, archived := runTurn(t, center, "hello"), runTurn(t, host, "ask me a question"), runTurn(t, host, "hello")
	waitTask(t, center, here, "the task of the center", hasStatus(protocol.TaskDone))
	waitTask(t, center, waits, "the question on the host", hasStatus(protocol.TaskNeedsInput))
	waitTask(t, center, archived, "the task of the host", hasStatus(protocol.TaskDone))
	if _, err := host.sessions.Archive(archived, true); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center, archived, "the archive", hasStatus(protocol.TaskArchived))

	check := func(what string, tasks []protocol.ControlTask, l *protocol.ControlLedger) {
		t.Helper()
		if len(tasks) != 0 {
			t.Errorf("%s: registered %+v", what, tasks)
		}
		list, err := cl.ListTasks(t.Context(), protocol.TaskListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if l == nil || l.Total != list.Total || len(l.Tasks) != len(list.Tasks) || l.Open() != 1 || l.Counts[protocol.TaskDone] != 1 || l.Counts[protocol.TaskArchived] != 1 || len(l.Hosts) != 2 {
			t.Fatalf("%s: ledger %+v, want the %d tasks of the list", what, l, list.Total)
		}
		if r := l.Tasks[0]; r.SessionID != waits || r.HostName != "alpha" || r.Status != protocol.TaskNeedsInput || len(r.Needs) != 1 {
			t.Errorf("%s: first %+v, want the one that has not ended", what, r)
		}
		for _, r := range l.Tasks {
			if r.Prompt != "" || r.Worktree != "" || r.History != nil || len(r.Needs) > 0 && r.Needs[0].Text != "" {
				t.Errorf("%s: the record tells too much: %+v", what, r)
			}
		}
	}
	digest, err := cl.ControlDigest(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	check("digest", digest.Tasks, digest.TaskLedger)
	sent := nextControlEvent(t, events, "the digest", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookControlDigest })
	check("webhook", sent.Digest.Tasks, sent.Digest.TaskLedger)
	st, err := cl.ControlStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check("status", st.Tasks, st.TaskLedger)
}

// Tasks that ended over a day ago are only counted, and the limit leaves out ended ones first.
func TestLedgerSummaryKeepsWhatHasNotEnded(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	now := time.Now().UTC()
	save := func(id, status string, age time.Duration) {
		t.Helper()
		at := now.Add(-age)
		// Records of another daemon, which this one leaves as they are.
		r := protocol.TaskRecord{ID: id, SessionID: "se-" + id, Status: status, CreatedAt: at, UpdatedAt: at}
		if protocol.TaskStatusEnded(status) {
			r.FinishedAt = &at
		}
		if err := d.store.CopyTaskRecords("srv-gone", []protocol.TaskRecord{r}, []int64{at.UnixMicro()}); err != nil {
			t.Fatal(err)
		}
	}
	save("old-open", protocol.TaskRunning, 72*time.Hour)
	save("old-ended", protocol.TaskArchived, 25*time.Hour)
	save("failed", protocol.TaskFailed, time.Hour)
	l := d.tasks.summary(now)
	if l.Total != 3 || len(l.Tasks) != 2 || l.Tasks[0].ID != "old-open" || !l.Tasks[0].HostOffline || l.Tasks[1].ID != "failed" || l.Counts[protocol.TaskArchived] != 1 {
		t.Fatalf("ledger %+v", l)
	}
	for i := range protocol.MaxControlLedgerTasks {
		save(fmt.Sprintf("done-%d", i), protocol.TaskDone, time.Minute)
	}
	l = d.tasks.summary(now)
	if l.Total != protocol.MaxControlLedgerTasks+3 || len(l.Tasks) != protocol.MaxControlLedgerTasks || l.Tasks[0].ID != "old-open" {
		t.Errorf("%d of %d tasks, the first %s", len(l.Tasks), l.Total, l.Tasks[0].ID)
	}
}

// A task in the ledger makes a digest worth sending when it is new, moves on or ends, but not when only its details change.
func TestLedgerNewsInTheDigest(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	now := time.Now()
	b.c.tick(now)
	hour := func(what string, want ...string) {
		t.Helper()
		now = now.Add(time.Hour)
		b.c.tick(now)
		b.want(what, want...)
	}
	save := func(status, phase string) {
		t.Helper()
		at := time.Now().UTC()
		r := protocol.TaskRecord{ID: "tk-1", Status: status, Phase: phase, UpdatedAt: at}
		if protocol.TaskStatusEnded(status) {
			r.FinishedAt = &at
		}
		if err := b.d.store.CopyTaskRecords("srv-h", []protocol.TaskRecord{r}, []int64{at.UnixMicro()}); err != nil {
			t.Fatal(err)
		}
	}
	const digest = protocol.HookControlDigest
	hour("the first digest", digest)
	hour("nothing changed")
	save(protocol.TaskQueued, "")
	hour("a task is queued", digest)
	save(protocol.TaskRunning, "thinking")
	hour("it runs", digest)
	save(protocol.TaskRunning, "running a tool")
	hour("only its phase changed")
	save(protocol.TaskFailed, "")
	hour("it ended", digest)
	save(protocol.TaskArchived, "")
	hour("it was archived")
}

// The hourly digest once went out without news from every fleet that worked, because the load of a host is part of its placement.
func TestLoadIsNoNewsForTheDigest(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	key := func(online bool, p *protocol.PlacementHost) string {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		return b.c.digestKeyLocked(protocol.ControlDigest{Hosts: []protocol.ControlDigestHost{{ServerID: "srv-h", Name: "alpha", Online: online, Placement: p}}})
	}
	idle := key(true, &protocol.PlacementHost{ServerID: "srv-h", Next: true})
	if busy := key(true, &protocol.PlacementHost{ServerID: "srv-h", Reason: "CPU is 98% used and its cap is 80%"}); busy != idle {
		t.Errorf("a busy host is news:\n%s\n%s", idle, busy)
	}
	if away := key(false, nil); away == idle {
		t.Error("a host that is away is no news")
	}
}
