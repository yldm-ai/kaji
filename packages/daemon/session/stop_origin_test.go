//go:build !js

package session

import (
	"errors"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// restartDaemon ends m as an update does, while its turns still run, and returns the daemon after it.
func restartDaemon(t *testing.T, m *Manager, sp *scriptedProvider) *Manager {
	t.Helper()
	m.HoldTurnsForClose()
	m.CaptureRunningForRestart()
	return newDaemon(t, m.store, sp)
}

// neverStarts fails when the session starts another turn than those it ran.
func neverStarts(t *testing.T, m *Manager, sp *scriptedProvider, id string, turns int) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	if got := sp.requestsFor(id); len(got) != turns || working(m, id) {
		t.Fatalf("%s ran %d turns, want %d; at work: %v", id, len(got), turns, working(m, id))
	}
}

// The daemon goes on with a turn that its restart cut. That is no message of the user, so the subagent still works for its lead.
func TestStopReachesASubagentThatWentOnAfterARestart(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub := startWorker(t, m, sp, lead.ID, "Alpha")
	m = restartDaemon(t, m, sp)
	m.ResumeRecoveredSessions("")
	waitFor(t, "both to go on", func() bool { return len(sp.requestsFor(lead.ID)) == 2 && len(sp.requestsFor(sub)) == 2 })
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both to stop", stopped(m, lead.ID, sub))
}

func TestAStopRightBeforeTheDaemonEndsHolds(t *testing.T) {
	alpha := &killedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
	m, st := newRewindTestManager(t, alpha)
	defer close(alpha.release)
	s, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	<-alpha.started
	if err := m.Stop(s.ID); err != nil {
		t.Fatal(err)
	}
	m.HoldTurnsForClose()
	m.CaptureRunningForRestart()
	next := &recordingProvider{id: "alpha"}
	m = newDaemon(t, st, next)
	m.ResumeRecoveredSessions("")
	time.Sleep(50 * time.Millisecond)
	next.mu.Lock()
	defer next.mu.Unlock()
	if len(next.turns) != 0 || !m.Stopped(s.ID) {
		t.Fatalf("the stopped session was asked %+v, held: %v", next.turns, m.Stopped(s.ID))
	}
}

func TestStopReachesASubagentWhoseFirstPromptWaits(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	m.HoldTurns(true)
	begin := func() string {
		t.Helper()
		s, err := m.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, Prompt: "begin", Config: protocol.SessionConfig{Provider: "scripted"}})
		if err != nil || len(s.QueuedMessages) != 1 {
			t.Fatalf("the prompt does not wait: %+v, %v", s.QueuedMessages, err)
		}
		return s.ID
	}
	sub := begin()
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	m.HoldTurns(false)
	neverStarts(t, m, sp, sub, 0)

	// The next daemon knows whose work a prompt is that waited for it.
	waitFor(t, "the lead to stop", stopped(m, lead.ID))
	startLead(t, m, sp, lead.ID)
	m.HoldTurns(true)
	late := begin()
	sp.gate(late)
	m = restartDaemon(t, m, sp)
	m.ResumeRecoveredSessions("")
	m.ResumeHeldTurns()
	waitFor(t, "the subagent to begin", func() bool { return len(sp.requestsFor(late)) == 1 })
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both to stop", stopped(m, lead.ID, late))
}

// Only what the user says ends for whom a session works. What the daemon says does not, and it wakes no stopped session.
func TestTheDaemonDoesNotSpeakForTheUser(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub := startWorker(t, m, sp, lead.ID, "Alpha")
	sp.release(sub)
	waitSettled(t, m, sub)
	news := protocol.SendSessionMessageRequest{SessionID: sub, Text: "a check failed", SentFor: protocol.SentForDaemon}
	sp.gate(sub)
	if _, err := m.SendMessage(news); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the subagent to go on", func() bool { return len(sp.requestsFor(sub)) == 2 })
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both to stop", stopped(m, lead.ID, sub))
	snap, err := m.SendMessage(news)
	if err != nil || len(snap.QueuedMessages) != 1 {
		t.Fatalf("the news does not wait: %+v, %v", snap.QueuedMessages, err)
	}
	neverStarts(t, m, sp, sub, 2)
	sp.release(sub)
	if _, err := m.PromoteQueuedMessageNow(sub, snap.QueuedMessages[0].ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message the user sent on", func() bool { return len(sp.requestsFor(sub)) == 3 })
}

// A creation can take longer than the stop and the user's next message together.
func TestAnEndedOperationStartsNobody(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	operation := m.OperationOf(lead.ID)
	empty := createChild(t, m, lead.ID, "Alpha")
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead to stop", stopped(m, lead.ID))
	startLead(t, m, sp, lead.ID)
	before := len(m.List("", true))
	create := protocol.CreateSessionRequest{CallerSessionID: lead.ID, Operation: operation, Prompt: "begin", Config: protocol.SessionConfig{Provider: "scripted"}}
	if _, err := m.Create(create); err == nil {
		t.Error("the ended operation started a subagent")
	}
	if _, err := m.SendFirstPrompt(protocol.SendSessionMessageRequest{SessionID: empty.ID, Text: "begin"}); err == nil {
		t.Error("a first prompt of the ended operation began")
	}
	if n := len(m.List("", true)); n != before-1 {
		t.Errorf("%d sessions, want %d: the empty one goes and no other comes", n, before-1)
	}
	create.Operation = ""
	if _, err := m.Create(create); err != nil {
		t.Errorf("the user's new work starts nobody: %v", err)
	}
	sp.release(lead.ID)
}

func TestStopOperationLeavesTheRestOfTheSession(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	mine := startWorker(t, m, sp, lead.ID, "Mine")
	sp.release(lead.ID)
	waitSettled(t, m, lead.ID)

	run := protocol.ScheduleRunSource("run-1")
	sp.gate(lead.ID)
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "check in", SentFor: run}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, lead.ID)
	its := startWorker(t, m, sp, lead.ID, "Its")
	m.StopOperation(lead.ID, run)
	waitFor(t, "the run to stop", stopped(m, lead.ID, its))
	time.Sleep(50 * time.Millisecond)
	if !working(m, mine) {
		t.Fatal("the user's subagent was stopped with the run")
	}
	sp.release(lead.ID)
	sp.release(mine)
	waitFor(t, "its report", func() bool { return len(finishRows(t, m, lead.ID)) == 1 })
	waitSettled(t, m, lead.ID)
	if got := m.OperationOf(lead.ID); got == run {
		t.Error("the report counts to the run that ended")
	}
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
}

// The user can give a stopped session work without a message to it, which has to stay so in the next daemon.
func TestAWorkerOfTheUserIsHeard(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	bot := createChild(t, m, "", "Bot")
	startLead(t, m, sp, bot.ID)
	if err := m.Stop(bot.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the bot to stop", stopped(m, bot.ID))
	w, err := m.Create(protocol.CreateSessionRequest{CallerSessionID: bot.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted", StartedBy: protocol.StartedByUser}})
	if err != nil {
		t.Fatal(err)
	}
	if w.Labels[startedByLabel] != "" {
		t.Errorf("the user's worker works for %s", w.Labels[startedByLabel])
	}
	if newDaemon(t, st, sp).Stopped(bot.ID) || m.Stopped(bot.ID) {
		t.Error("the bot does not hear of its new worker")
	}
}

func TestStopOfAnIdleSessionHoldsNothing(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	s := createChild(t, m, "", "Idle")
	if err := m.Stop(s.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.NotifyLock(s.ID, protocol.SessionNotificationFinished, "build", "the lock is yours"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lock to start it", func() bool { return len(sp.requestsFor(s.ID)) == 1 })
}

func TestADenialThatStopsEndsWhatTheSessionStarted(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "needs-permission"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request", func() bool { s, _ := m.Get(lead.ID); return len(s.PendingPermissions) == 1 })
	sub := startWorker(t, m, sp, lead.ID, "Alpha")
	snap, _ := m.Get(lead.ID)
	if err := m.ResolvePermission(protocol.PermissionResponseRequest{SessionID: lead.ID, PermissionID: snap.PendingPermissions[0].ID, Decision: protocol.PermissionDeny, Interrupt: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both to stop", stopped(m, lead.ID, sub))
}

// A worker ends with what it started, here as on another host.
func TestASwarmEndsWhatItsWorkersStarted(t *testing.T) {
	for _, kind := range []string{protocol.LimitSwarmEnded, protocol.LimitSwarmCost} {
		m, sp, _ := newOrchestrationManager(t)
		lead := createChild(t, m, "", "Lead")
		worker := startSwarmWorker(t, m, sp, lead.ID, "Beta")
		below := startWorker(t, m, sp, worker, "Below")
		id := m.Swarms()[0].ID
		if kind == protocol.LimitSwarmEnded {
			if err := m.EndSwarm(id); err != nil {
				t.Fatal(err)
			}
		} else {
			m.markSwarmStopped(id, protocol.TurnLimit{StopID: newStopID(), Kind: kind})
			m.CheckSwarmBudget(id)
		}
		waitFor(t, kind+" to stop both", stopped(m, worker, below))
		neverStarts(t, m, sp, worker, 1)
	}
}

// The message that was taken from the queue last has no turn yet, so the session reads as idle. A stop at this moment ends work all the same.
func TestAStopBetweenTwoTurnsHolds(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	s := createChild(t, m, "", "Between")
	la, _ := m.lookup(s.ID)
	la.mu.Lock()
	delivered := la.beginHandoverLocked()
	la.mu.Unlock()
	if err := m.Stop(s.ID); err != nil {
		t.Fatal(err)
	}
	delivered()
	if !m.Stopped(s.ID) {
		t.Error("the stop holds nothing")
	}
	if err := m.NotifyLock(s.ID, protocol.SessionNotificationFinished, "build", "the lock is yours"); err != nil {
		t.Fatal(err)
	}
	neverStarts(t, m, sp, s.ID, 0)
}

// The last tool calls of a stopped lead can still be on their way. None of them wakes a subagent that was stopped with it.
func TestAStoppedLeadFreesNobody(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	startLead(t, m, sp, lead.ID)
	sub := startWorker(t, m, sp, lead.ID, "Alpha")
	r, err := m.Deliver(protocol.SendSessionMessageRequest{SessionID: sub, Text: "and the folders", SourceSessionID: lead.ID})
	if err != nil || r.QueuedMessageID == "" {
		t.Fatalf("Deliver = %+v, %v", r, err)
	}
	if err := m.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both to stop", stopped(m, lead.ID, sub))
	if _, err := m.SendQueuedNow(sub, lead.ID, r.QueuedMessageID); !errors.Is(err, errSenderStopped) {
		t.Errorf("SendQueuedNow = %v", err)
	}
	five := 5.0
	if _, err := m.SetLimits(protocol.SessionLimitsSetRequest{SessionID: sub, MaxCostUSD: &five}, lead.ID); !errors.Is(err, errSenderStopped) {
		t.Errorf("SetLimits = %v", err)
	}
	if err := m.resumeAfterLimit(sub, lead.ID, true); !errors.Is(err, errSenderStopped) {
		t.Errorf("resumeAfterLimit = %v", err)
	}
	neverStarts(t, m, sp, sub, 1)
	sp.release(sub)
	sp.release(lead.ID)
	if _, err := m.PromoteQueuedMessageNow(sub, r.QueuedMessageID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message the user sent on", func() bool { return len(sp.requestsFor(sub)) == 2 })
}

// A turn can take a while to end after the stop. What the user writes meanwhile runs when it has, unless the user stops once more.
func TestAMessageRightAfterTheStopRuns(t *testing.T) {
	for _, again := range []bool{false, true} {
		alpha := &killedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
		m, _ := newRewindTestManager(t, alpha)
		s, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"})
		if err != nil {
			t.Fatal(err)
		}
		<-alpha.started
		if err := m.Stop(s.ID); err != nil {
			t.Fatal(err)
		}
		if snap, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: s.ID, Text: "go on"}); err != nil || len(snap.QueuedMessages) != 1 {
			t.Fatalf("the message does not wait for the turn: %+v, %v", snap.QueuedMessages, err)
		}
		if again {
			if err := m.Stop(s.ID); err != nil {
				t.Fatal(err)
			}
		}
		alpha.started = make(chan struct{})
		close(alpha.release)
		if !again {
			select {
			case <-alpha.started:
			case <-time.After(5 * time.Second):
				t.Error("the user's message stays in the queue")
			}
			continue
		}
		waitFor(t, "the turn to end", stopped(m, s.ID))
		time.Sleep(50 * time.Millisecond)
		if snap, _ := m.Get(s.ID); len(snap.QueuedMessages) != 1 || working(m, s.ID) {
			t.Errorf("the message started after the second stop: %+v", snap)
		}
	}
}
