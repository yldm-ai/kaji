//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// farDaemon answers for another host, on which one subagent runs.
type farDaemon struct {
	mu sync.Mutex
	// away makes every call fail, old means that it does not know MsgStopStartedReq, and wrote is what was written to the session last.
	away, old bool
	wrote     string
	left      bool
	asked     []string
}

func (h *farDaemon) IsLocal(id string) bool { return id == "" || id == "kaji-here" }

func (h *farDaemon) Call(_ context.Context, serverID, msg string, in, out any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.away {
		return errors.New("host is not connected: Studio")
	}
	switch req := in.(type) {
	case protocol.StopStartedRequest:
		if h.old {
			return errors.New("unsupported RPC: " + msg)
		}
		h.asked = append(h.asked, serverID+"/"+req.SessionID+" for "+req.StartedBy)
		out.(*protocol.StopStartedResponse).Left = h.left
	case protocol.SessionAbortRequest:
		h.asked = append(h.asked, "abort "+req.SessionID)
	default:
		if msg != protocol.MsgFetchSessionReq {
			return errors.New("unexpected " + msg)
		}
		out.(*protocol.SessionSnapshot).LastUserText = h.wrote
	}
	return nil
}

func (h *farDaemon) change(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}

func (h *farDaemon) heard() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.asked, "; ")
}

func newFarManager(t *testing.T) (*Manager, *scriptedProvider, *store.Store, *farDaemon, store.RemoteSubagent) {
	t.Helper()
	m, sp, st := newOrchestrationManager(t)
	host := linkFar(m, &farDaemon{wrote: "count the files"})
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub := store.RemoteSubagent{ServerID: "kaji-far", HostName: "Studio", SessionID: "se-far", LeadSessionID: lead.ID, Title: "Alpha", LastPrompt: "count the files", CreatedAt: time.Now().UTC()}
	if err := errors.Join(m.StartElsewhere(sub), m.StartedElsewhere(sub, nil)); err != nil {
		t.Fatal(err)
	}
	return m, sp, st, host, sub
}

func linkFar(m *Manager, h *farDaemon) *farDaemon {
	m.elsewhere.retry = 10 * time.Millisecond
	m.SetHostID("kaji-here")
	m.SetRemoteSessions(h)
	return h
}

func remoteStops(t *testing.T, m *Manager, id string) string {
	t.Helper()
	rows, _, _, err := m.store.FetchTimeline(id, 0, 1000, false)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		if s := r.Item.RemoteStop; s != nil {
			out = append(out, s.State)
		}
	}
	return strings.Join(out, " ")
}

// The wish to stop outlives the daemon that had it.
func TestAStopIsSentAfterARestart(t *testing.T) {
	m, sp, st, host, sub := newFarManager(t)
	mid := startWorker(t, m, sp, sub.LeadSessionID, "Middle")
	below := sub
	below.SessionID, below.LeadSessionID = "se-below", mid
	if err := m.StartElsewhere(below); err != nil {
		t.Fatal(err)
	}
	host.change(func() { host.away = true })
	if err := m.Stop(sub.LeadSessionID); err != nil {
		t.Fatal(err)
	}
	// The user looks at the lead, also for what a subagent of it started.
	waitFor(t, "the lead to say that both still run", func() bool { return remoteStops(t, m, sub.LeadSessionID) == "waiting waiting" })
	time.Sleep(30 * time.Millisecond)
	if err := m.Delete(mid); err != nil {
		t.Fatal(err)
	}
	m.closing.Store(true)

	next := newDaemon(t, st, sp)
	host.change(func() { host.away = false })
	linkFar(next, host)
	waitFor(t, "the host to be asked", func() bool {
		return strings.Contains(host.heard(), "kaji-far/se-far for kaji-here/"+sub.LeadSessionID) && strings.Contains(host.heard(), "kaji-far/se-below for kaji-here/"+mid)
	})
	waitFor(t, "the lead to say that they stopped", func() bool { return remoteStops(t, next, sub.LeadSessionID) == "waiting waiting stopped stopped" })
	if got := next.elsewhere.of(mid); len(got) != 0 {
		t.Errorf("the subagent of a deleted session is still kept: %+v", got)
	}
}

func TestTheLeadIsToldWhatStillRuns(t *testing.T) {
	m, sp, _, host, sub := newFarManager(t)
	m.elsewhere.retry = time.Hour
	host.change(func() { host.away = true })
	if err := m.Stop(sub.LeadSessionID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead to stop", stopped(m, sub.LeadSessionID))
	sp.release(sub.LeadSessionID)
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: sub.LeadSessionID, Text: "what now?"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the user's turn", func() bool { return len(sp.requestsFor(sub.LeadSessionID)) > 1 })
	if got := sp.requestsFor(sub.LeadSessionID)[1].Prompt; !strings.Contains(got, "could not be reached yet and may still run") || !strings.Contains(got, sub.Ref()+" on Studio") {
		t.Fatalf("the lead was asked %q", got)
	}
	// New work for it must not be ended by the old stop.
	if _, err := m.SpeakElsewhere(t.Context(), sub.LeadSessionID, sub.Ref()); err == nil {
		t.Fatal("the lead could write to a subagent that is still to be stopped")
	}
	host.change(func() { host.away = false })
	from, err := m.SpeakElsewhere(t.Context(), sub.LeadSessionID, sub.Ref())
	if err != nil || from != "kaji-here/"+sub.LeadSessionID {
		t.Fatalf("SpeakElsewhere = %q, %v", from, err)
	}
	if _, ok := m.elsewhere.wanted(sub.Ref()); ok || host.heard() == "" {
		t.Error("the stop did not reach the subagent before the new work")
	}
}

// A Kaji from before MsgStopStartedReq stops a session for anybody, so the lead's daemon looks first who wrote to it last.
func TestStopOnAnOlderHost(t *testing.T) {
	for wrote, want := range map[string]string{"count the files": "abort se-far", "I go on with this": ""} {
		m, _, _, host, sub := newFarManager(t)
		host.change(func() { host.old, host.wrote = true, wrote })
		if err := m.Stop(sub.LeadSessionID); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the answer", func() bool { _, ok := m.elsewhere.wanted(sub.Ref()); return !ok })
		if got := host.heard(); got != want {
			t.Errorf("last written %q: the host was asked %q, want %q", wrote, got, want)
		}
	}
}

// The host may have made the session although its answer was lost, or while the lead was stopped.
func TestASubagentInTheMakingIsStopped(t *testing.T) {
	m, _, _, host, sub := newFarManager(t)
	refused, lost := sub, sub
	refused.SessionID, lost.SessionID = "se-refused", "se-lost"
	if err := errors.Join(m.StartElsewhere(refused), m.StartElsewhere(lost)); err != nil {
		t.Fatal(err)
	}
	if err := m.StartedElsewhere(refused, errors.New("workspace not found")); err == nil {
		t.Error("a refusal was taken as success")
	}
	if err := m.StartedElsewhere(lost, client.ErrConnectionLost); err == nil {
		t.Error("a lost answer was taken as success")
	}
	if err := m.Stop(sub.LeadSessionID); err != nil {
		t.Fatal(err)
	}
	late := sub
	late.SessionID = "se-late"
	if err := m.StartedElsewhere(late, nil); !errors.Is(err, errSenderStopped) {
		t.Errorf("a subagent that came after the stop: %v", err)
	}
	if err := m.StartElsewhere(late); !errors.Is(err, errSenderStopped) {
		t.Errorf("a stopped lead started another one: %v", err)
	}
	waitFor(t, "the stops", func() bool {
		return strings.Contains(host.heard(), "se-lost") && strings.Contains(host.heard(), "se-late") && strings.Contains(host.heard(), "se-far")
	})
	if strings.Contains(host.heard(), "se-refused") {
		t.Error("a session that never was is still kept")
	}
}

// A subagent whose work is known to be over does not run, so nobody is told that it does.
func TestNoNoticeAboutAFinishedSubagent(t *testing.T) {
	m, _, st, host, sub := newFarManager(t)
	done := time.Now().Add(-time.Hour).UTC()
	rec := protocol.TaskRecord{ID: "tk-far", ServerID: sub.ServerID, SessionID: sub.SessionID, Status: protocol.TaskDone, FinishedAt: &done, CreatedAt: done, UpdatedAt: done}
	if err := st.CopyTaskRecords(sub.ServerID, []protocol.TaskRecord{rec}, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if !m.endedElsewhere(sub) {
		t.Fatal("the ledger is not asked")
	}
	host.change(func() { host.away = true })
	if err := m.Stop(sub.LeadSessionID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := remoteStops(t, m, sub.LeadSessionID); got != "" {
		t.Errorf("the conversation says %q", got)
	}
	// The ledger has not heard of what it was asked since.
	m.SpokeElsewhere(sub.LeadSessionID, sub.Ref(), "and the folders")
	waitFor(t, "the notice", func() bool { return remoteStops(t, m, sub.LeadSessionID) == "waiting" })
}

// The time limit of a schedule ends what its run started, here as elsewhere, and a creation that outlasts it is stopped as well.
func TestOneOperationIsStoppedElsewhere(t *testing.T) {
	m, _, _, host, sub := newFarManager(t)
	run := protocol.ScheduleRunSource("run-1")
	ofRun, late := sub, sub
	ofRun.SessionID, ofRun.Operation = "se-run", run
	late.SessionID, late.Operation = "se-late", run
	if err := errors.Join(m.StartElsewhere(ofRun), m.StartElsewhere(late)); err != nil {
		t.Fatal(err)
	}
	m.StopOperation(sub.LeadSessionID, run)
	waitFor(t, "the stop of the run's subagents", func() bool {
		return strings.Contains(host.heard(), "se-run") && strings.Contains(host.heard(), "se-late")
	})
	if err := m.StartedElsewhere(late, nil); !errors.Is(err, errSenderStopped) {
		t.Errorf("a subagent that came after the time limit: %v", err)
	}
	if strings.Contains(host.heard(), "se-far") || m.Stopped(sub.LeadSessionID) {
		t.Errorf("what the user started was stopped too: %s", host.heard())
	}
}

// What counts on the host of the subagent: who started it is on another host, and only the user there takes it over.
func TestASubagentOfAnotherHost(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	m.SetHostID("kaji-far")
	const lead = "kaji-here/se-lead"
	create := func(title string) string {
		t.Helper()
		s, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: title, StartedBy: lead}})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	sub, unused := create("Alpha"), create("Unused")
	sp.gate(sub)
	if _, err := m.SendFirstPrompt(protocol.SendSessionMessageRequest{SessionID: sub, Text: "count the files"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "its turn", func() bool { return len(sp.requestsFor(sub)) == 1 })
	if left, err := m.StopStarted(sub, "kaji-here/se-other"); err != nil || !left {
		t.Fatalf("a session that did not start it stopped it: %t, %v", left, err)
	}
	if left, err := m.StopStarted(sub, lead); err != nil || left {
		t.Fatalf("StopStarted = %t, %v", left, err)
	}
	waitFor(t, "it to stop", stopped(m, sub))
	sp.release(sub)
	sp.gate(sub)

	// The lead writes again once its user has.
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: sub, Text: "and the folders", SentFor: lead}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "its second turn", func() bool { return len(sp.requestsFor(sub)) == 2 })
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: sub, Text: "I go on", ActiveTurnBehavior: protocol.ActiveTurnQueue}); err != nil {
		t.Fatal(err)
	}
	if left, err := m.StopStarted(sub, lead); err != nil || !left {
		t.Errorf("the user's session was stopped: %t, %v", left, err)
	}

	// The stop came between the creation and its first prompt.
	m.holdStopped(unused, nil)
	if _, err := m.SendFirstPrompt(protocol.SendSessionMessageRequest{SessionID: unused, Text: "count the files"}); !errors.Is(err, errSenderStopped) {
		t.Errorf("the first prompt of a stopped subagent: %v", err)
	}
	if _, ok := m.Get(unused); ok {
		t.Error("the empty session stays")
	}
	sp.release(sub)
}

// A request that could go to any host names its starter by reference, also when it stays on the host of the starter.
func TestAStarterByItsOwnReference(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	m.SetHostID("kaji-here")
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", StartedBy: m.SelfRef(lead.ID)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := sub.Labels[startedByLabel]; got != lead.ID {
		t.Fatalf("it works for %q, want %q", got, lead.ID)
	}
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	if !m.Stopped(sub.ID) {
		t.Error("the stop did not reach it")
	}
	if _, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", StartedBy: m.SelfRef(lead.ID)}}); !errors.Is(err, errSenderStopped) {
		t.Errorf("a stopped lead started another one: %v", err)
	}
	sp.release(lead.ID)
}
