//go:build !js

package session

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// working reports whether a turn of the session runs.
func working(m *Manager, id string) bool {
	snap, _ := m.Get(id)
	return snap.ActiveTurnID != ""
}

func stopped(m *Manager, ids ...string) func() bool {
	return func() bool { return !slices.ContainsFunc(ids, func(id string) bool { return working(m, id) }) }
}

func startSwarmWorker(t *testing.T, m *Manager, sp *scriptedProvider, leadID, title string) string {
	t.Helper()
	w := createChild(t, m, leadID, title)
	openSwarm(t, m, leadID, map[string]SwarmWorker{w.ID: {Branch: "kaji/" + title}}, w.ID)
	sp.gate(w.ID)
	if _, err := m.Deliver(protocol.SendSessionMessageRequest{SessionID: w.ID, Text: "work on " + title, SourceSessionID: leadID}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, w.ID)
	return w.ID
}

func TestStopEndsWhatTheSessionStarted(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub := startWorker(t, m, sp, lead.ID, "Alpha")
	deep := startWorker(t, m, sp, sub, "Deep")
	worker := startSwarmWorker(t, m, sp, lead.ID, "Beta")

	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "everything to stop", stopped(m, lead.ID, sub, deep, worker))
	waitFor(t, "the swarm to end", func() bool { return len(m.Swarms()) == 0 })
	time.Sleep(50 * time.Millisecond)
	for id, turns := range map[string]int{lead.ID: 1, sub: 1, deep: 1, worker: 1} {
		if got := sp.requestsFor(id); len(got) != turns {
			t.Fatalf("%s ran %d turns; the last one: %q", id, len(got), got[len(got)-1].Prompt)
		}
	}

	// A new daemon wakes nobody either.
	m = newDaemon(t, st, sp)
	time.Sleep(50 * time.Millisecond)
	m.tellCaller(lead.ID, "a late report", &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindNotification, SessionID: sub, Event: protocol.SessionNotificationFinished}, false)
	if working(m, lead.ID) || len(sp.requestsFor(lead.ID)) != 1 {
		t.Fatal("the lead was started again after a restart")
	}

	sp.release(lead.ID)
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "what did you get done?"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the user's turn", func() bool { return len(sp.requestsFor(lead.ID)) > 1 })
	if got := sp.requestsFor(lead.ID)[1].Prompt; !strings.HasPrefix(got, "what did you get done?") || !strings.Contains(got, sub) || !strings.Contains(got, "stopped") {
		t.Fatalf("the lead was asked %q", got)
	}
	waitSettled(t, m, lead.ID)
	sp.release(sub)
	if _, err := m.Deliver(protocol.SendSessionMessageRequest{SessionID: sub, Text: "go on", SourceSessionID: lead.ID, NotifyOnFinish: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the subagent to go on", func() bool { return len(sp.requestsFor(sub)) == 2 })
	waitFor(t, "its report", func() bool { return len(finishRows(t, m, lead.ID)) > 0 })
}

func TestStopOfASubagentLeavesTheOthers(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	a, b := startWorker(t, m, sp, lead.ID, "Alpha"), startWorker(t, m, sp, lead.ID, "Beta")
	deep := startWorker(t, m, sp, a, "Deep")
	if err := m.Stop(a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the subagent to stop", stopped(m, a, deep))
	if !working(m, lead.ID) || !working(m, b) {
		t.Fatal("the lead or the other subagent was stopped too")
	}
	sp.release(lead.ID)
	waitFor(t, "the lead to hear of it", func() bool { return len(finishRows(t, m, lead.ID)) == 1 })
	sp.release(b)
}

// A subagent that waits for its own ones has no turn to stop; whoever waits for it hears of the stop all the same.
func TestStopOfAWaitingSubagentIsReported(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	m.SetLockWaits(func(string) (string, bool) { return "build", true })
	a := startWorker(t, m, sp, lead.ID, "Alpha")
	sp.release(a)
	waitSettled(t, m, a)
	waitFor(t, "the lead to follow it", func() bool {
		subs := m.FinishSubscriptions(lead.ID)
		return len(subs) == 1 && subs[0].FollowingSince != nil
	})
	if err := m.Stop(a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead to hear of it", func() bool { return len(finishRows(t, m, lead.ID)) == 1 })
	if err := m.NotifyLock(a, protocol.SessionNotificationFinished, "build", "the lock is yours"); err != nil {
		t.Fatal(err)
	}
	if working(m, a) || len(sp.requestsFor(a)) != 1 {
		t.Fatal("a lock started the stopped session")
	}
}

func TestStopLeavesTheUsersSessions(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	run := func(id, text string) {
		t.Helper()
		sp.gate(id)
		if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, sp, id)
	}
	other := createChild(t, m, "", "Other")
	run(other.ID, "the user's own")
	side, err := m.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	run(side.ID, "a question beside it")
	fork, err := m.create(protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "scripted", Title: "Fork", ParentSessionID: lead.ID}}, "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	run(fork.ID, "another way")
	taken := startWorker(t, m, sp, lead.ID, "Taken")
	sp.release(taken)
	waitSettled(t, m, taken)
	run(taken, "I go on with this myself")
	below := startWorker(t, m, sp, taken, "Below")

	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead to stop", stopped(m, lead.ID))
	time.Sleep(50 * time.Millisecond)
	for what, id := range map[string]string{"another session of the project": other.ID, "a side chat": side.ID, "a fork": fork.ID, "a subagent the user goes on with": taken, "what that one started": below} {
		if !working(m, id) {
			t.Errorf("%s was stopped", what)
		}
		sp.release(id)
	}
}

// A message into the running turn of a subagent makes that one the user's too.
func TestStopLeavesASubagentTheUserSteered(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub := startWorker(t, m, sp, lead.ID, "Alpha")
	if _, err := m.Steer(protocol.SteerSessionRequest{SessionID: sub, Text: "look at the tests first"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead to stop", stopped(m, lead.ID))
	time.Sleep(50 * time.Millisecond)
	if snap, _ := m.Get(sub); snap.ActiveTurnID == "" || len(sp.requestsFor(sub)) != 1 {
		t.Fatal("the subagent the user steered was stopped with its lead")
	}
	sp.release(sub)
}

func TestAStoppedSessionStartsNobody(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	child := createChild(t, m, lead.ID, "Alpha")
	startLead(t, m, sp, lead.ID)
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	// Both can be on their way as the turn is stopped.
	if _, err := m.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, Prompt: "begin", Config: protocol.SessionConfig{Provider: "scripted"}}); err == nil {
		t.Error("a stopped session started a subagent")
	}
	if _, err := m.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "begin", SourceSessionID: lead.ID}); err == nil {
		t.Error("a stopped session gave work to its subagent")
	}
	waitFor(t, "the lead to stop", stopped(m, lead.ID))
	if len(sp.requestsFor(child.ID)) != 0 {
		t.Error("the subagent began")
	}
}

// Reports that arrive while the lead is being stopped must not start it again, whichever comes first.
func TestStopWinsAgainstReportsOnTheirWay(t *testing.T) {
	for range 20 {
		m, sp, _ := newOrchestrationManager(t)
		lead := createChild(t, m, "", "Lead")
		startLead(t, m, sp, lead.ID)
		var ids []string
		for _, name := range []string{"a", "b", "c", "d"} {
			ids = append(ids, startWorker(t, m, sp, lead.ID, name))
		}
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Go(func() { sp.release(id) })
		}
		wg.Go(func() { _ = m.Stop(lead.ID) })
		wg.Wait()
		waitFor(t, "everything to stop", stopped(m, append(ids, lead.ID)...))
		time.Sleep(10 * time.Millisecond)
		if n := len(sp.requestsFor(lead.ID)); n != 1 || working(m, lead.ID) {
			t.Fatalf("the lead ran %d turns", n)
		}
	}
}

func TestStopReachesAnotherHost(t *testing.T) {
	m, _, _ := newOrchestrationManager(t)
	host := &abortedHost{}
	m.SetRemoteSessions(host)
	lead := createChild(t, m, "", "Lead")
	sub := store.FinishSubscription{ID: "fs-far", CallerSessionID: lead.ID, ChildSessionID: "kaji-far/se-far", CreatedAt: time.Now(), Remote: &store.RemoteChild{ServerID: "kaji-far", SessionID: "se-far", HostName: "far"}}
	m.orch.mu.Lock()
	m.orch.putSubLocked(sub)
	m.orch.mu.Unlock()
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the host to be asked", func() bool { host.mu.Lock(); defer host.mu.Unlock(); return slices.Contains(host.ids, "se-far") })
	if len(m.FinishSubscriptions(lead.ID)) != 0 {
		t.Error("the lead still waits for it")
	}
}

type abortedHost struct {
	mu  sync.Mutex
	ids []string
}

func (h *abortedHost) IsLocal(id string) bool { return id == "" }
func (h *abortedHost) Call(_ context.Context, _, msg string, in, _ any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req, ok := in.(protocol.SessionAbortRequest); ok && msg == protocol.MsgAbortSessionReq && !req.TurnOnly {
		h.ids = append(h.ids, req.SessionID)
	}
	return nil
}

func newDaemon(t *testing.T, st *store.Store, p providers.Provider) *Manager {
	t.Helper()
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	m, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// closingProvider keeps subagents in the background until its session is closed.
type closingProvider struct {
	*scriptedProvider
	closed chan string
}

func (p *closingProvider) CloseSession(id string) { p.closed <- id }

func TestStopEndsSubagentsInTheBackground(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &closingProvider{newScriptedProvider(), make(chan string, 8)}
	m := newDaemon(t, st, p)
	lead := createChild(t, m, "", "Lead")
	r := &sessionReporter{m: m, sessionID: lead.ID, provider: "scripted"}
	if err := m.Stop(lead.ID); err != nil || len(p.closed) != 0 {
		t.Fatalf("closed the provider of a session with nothing in the background: %v", err)
	}
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentRunning, Background: true})
	if err := m.Stop(lead.ID); err != nil || len(p.closed) != 1 {
		t.Fatalf("the provider goes on: %v", err)
	}
	// Whatever wakes the provider by itself now is stopped at once.
	ctx, _, done, ok := m.startAutonomousTurn(lead.ID, "turn-own")
	if !ok || ctx.Err() == nil {
		t.Fatal("the stopped session went on by itself")
	}
	done(providers.TurnResult{}, ctx.Err())
	if working(m, lead.ID) {
		t.Fatal("its turn did not end")
	}
}
