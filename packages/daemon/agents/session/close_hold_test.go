//go:build !js

package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// interruptTurn leaves a session as a daemon does that closed before the turn of item began, with prompts waiting behind it, and returns the manager of the next daemon.
func interruptTurn(t *testing.T, item protocol.TimelineItem, queued ...string) (next *Manager, sessionID string) {
	t.Helper()
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "alpha"})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurnsForClose()
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.snap.Status, la.snap.ActiveTurnID = protocol.SessionStatusRunning, item.TurnID
	for _, text := range queued {
		la.snap.QueuedMessages = append(la.snap.QueuedMessages, protocol.QueuedMessage{ID: "q-" + text, Text: text})
	}
	la.mu.Unlock()
	if _, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, item); err != nil {
		t.Fatal(err)
	}
	if n := mgr.CaptureRunningForRestart(); n != 1 {
		t.Fatalf("captured %d sessions", n)
	}
	if next, err = NewManager(mgr.store, mgr.registry); err != nil {
		t.Fatal(err)
	}
	return next, ag.ID
}

func shownPrompts(t *testing.T, mgr *Manager, sessionID string) (texts []string) {
	t.Helper()
	page, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Rows {
		if r.Item.Type == protocol.TimelineUserMessage && !r.Retired {
			texts = append(texts, r.Item.Text)
		}
	}
	return texts
}

func TestPromptWhoseTurnNeverBeganIsSentAgain(t *testing.T) {
	mgr, id := interruptTurn(t, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "first"}, "second", "third")
	mgr.ResumeRecoveredSessions("")
	want := []string{"first", "second", "third"}
	waitFor(t, "every prompt to run", func() bool {
		s, _ := mgr.Get(id)
		return s.Status == protocol.SessionStatusIdle && len(s.QueuedMessages) == 0 && len(shownPrompts(t, mgr, id)) >= len(want)
	})
	if got := shownPrompts(t, mgr, id); !slices.Equal(got, want) {
		t.Fatalf("prompts %q, want %q", got, want)
	}
}

func TestSessionMessageWhoseTurnNeverBeganIsPassedOn(t *testing.T) {
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindNotification, SessionID: "s-other", Title: "Other"}
	mgr, id := interruptTurn(t, sourcedMessageItem(protocol.TimelineItem{ID: "msg-1", TurnID: "turn-1", Text: "the build is green"}, src))
	mgr.ResumeRecoveredSessions("")
	waitFor(t, "the message to reach the session", func() bool {
		got := shownPrompts(t, mgr, id)
		return len(got) == 1 && strings.Contains(got[0], "the build is green")
	})
}

func TestClosingDaemonStartsNoTurn(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	// A session still taking up its worker's past events knows only in memory that it holds a prompt.
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.reattaching = true
	la.mu.Unlock()
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurns(true)
	mgr.HoldTurnsForClose()
	mgr.HoldTurns(false)
	mgr.reattached(la)
	if s, _ := mgr.Get(ag.ID); s.Status == protocol.SessionStatusRunning || len(s.QueuedMessages) != 1 {
		t.Fatalf("status %s, queue %d; want idle with one queued", s.Status, len(s.QueuedMessages))
	}
	next, err := NewManager(mgr.store, mgr.registry)
	if err != nil {
		t.Fatal(err)
	}
	next.ResumeHeldTurns()
	waitFor(t, "the prompt to run in the next daemon", func() bool {
		s, _ := next.Get(ag.ID)
		return s.Status == protocol.SessionStatusIdle && len(s.QueuedMessages) == 0 && s.LastUserText == "one"
	})
}

// A turn that ends well while its daemon closes is done, so the next daemon must not ask the session to continue it.
func TestTurnThatEndsWhileTheDaemonClosesIsNotContinued(t *testing.T) {
	alpha := &gatedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
	mgr, _ := newRewindTestManager(t, alpha)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	<-alpha.started
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "two"}); err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurnsForClose()
	if n := mgr.CaptureRunningForRestart(); n != 1 {
		t.Fatalf("captured %d sessions", n)
	}
	close(alpha.release)
	waitFor(t, "the turn to end", func() bool { s, _ := mgr.Get(ag.ID); return s.Status == protocol.SessionStatusIdle })
	if s, _ := mgr.Get(ag.ID); s.Labels[resumeOnStartupLabel] != "" || len(s.QueuedMessages) != 1 {
		t.Fatalf("labels %v, queue %q; want no mark and one queued", s.Labels, queuedTexts(s))
	}
}

// killedProvider runs turns until release is closed; then its process is gone.
type killedProvider struct {
	recordingProvider
	started chan struct{}
	release chan struct{}
}

func (p *killedProvider) RunTurn(ctx context.Context, _ providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	sink.OnAssistantDelta("half of the")
	close(p.started)
	<-p.release
	if ctx.Err() != nil {
		return providers.TurnResult{}, ctx.Err()
	}
	return providers.TurnResult{Persistence: &protocol.SessionPersistenceHandle{Provider: "alpha", ProviderSessionID: "kept"}}, errors.New("signal: killed")
}

// A closing daemon kills the providers. The next one goes on with their turns, so nobody hears that they failed.
func TestTurnThatTheClosingDaemonCutsDoesNotFail(t *testing.T) {
	alpha := &killedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
	mgr, st := newRewindTestManager(t, alpha)
	var settled atomic.Int32
	mgr.Subscribe("watch", Listener{OnTurnSettled: func(TurnSettled) { settled.Add(1) }})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	<-alpha.started
	mgr.HoldTurnsForClose()
	mgr.CaptureRunningForRestart()
	close(alpha.release)
	waitFor(t, "the turn to be left", func() bool { s, _ := mgr.Get(ag.ID); return s.Persistence != nil })
	time.Sleep(50 * time.Millisecond)
	if s, _ := mgr.Get(ag.ID); s.Status != protocol.SessionStatusRunning || s.LastError != "" || s.AttentionRequired || settled.Load() != 0 {
		t.Fatalf("status %s, error %q, attention %v, %d turns settled", s.Status, s.LastError, s.AttentionRequired, settled.Load())
	}

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	next := &recordingProvider{id: "alpha"}
	reg.Register(next)
	after, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if !after.GoesOn(ag.ID) {
		t.Fatal("the session does not count as going on")
	}
	after.ResumeRecoveredSessions("go on")
	res, err := after.WaitForWork(t.Context(), ag.ID)
	if err != nil || res.LastMessage != "reply" || res.Session.AttentionReason == protocol.AttentionError {
		t.Fatalf("after the restart = %+v, %v", res, err)
	}
	if turn := next.lastTurn(); turn.Resume == nil || turn.Resume.ProviderSessionID != "kept" || turn.Prompt != "go on" {
		t.Fatalf("the turn after the restart = %+v", turn)
	}
	if after.GoesOn(ag.ID) {
		t.Fatal("the session still counts as going on")
	}
}

// Whoever stops a turn while its daemon closes does not want it back.
func TestTurnStoppedWhileTheDaemonClosesIsNotContinued(t *testing.T) {
	alpha := &killedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
	mgr, _ := newRewindTestManager(t, alpha)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	<-alpha.started
	mgr.HoldTurnsForClose()
	mgr.CaptureRunningForRestart()
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	close(alpha.release)
	waitFor(t, "the turn to end", func() bool { s, _ := mgr.Get(ag.ID); return s.Status == protocol.SessionStatusIdle })
	if s, _ := mgr.Get(ag.ID); s.Labels[resumeOnStartupLabel] != "" {
		t.Fatalf("labels %v", s.Labels)
	}
}

// leavingProvider returns from its turn as one does whose worker the closing daemon let go of.
type leavingProvider struct {
	recordingProvider
	started, release chan struct{}
}

func (p *leavingProvider) RunTurn(context.Context, providers.TurnRequest, providers.EventSink) (providers.TurnResult, error) {
	close(p.started)
	<-p.release
	return providers.TurnResult{}, providers.ErrTurnDetached
}

// The next daemon goes on with a turn that was left, unless the user stopped it before the close.
func TestLeftTurnIsOnlyContinuedWhenNobodyStoppedIt(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		alpha := &leavingProvider{recordingProvider{id: "alpha"}, make(chan struct{}), make(chan struct{})}
		mgr, st := newRewindTestManager(t, alpha)
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"})
		if err != nil {
			t.Fatal(err)
		}
		<-alpha.started
		if stopped {
			if err := mgr.Abort(ag.ID); err != nil {
				t.Fatal(err)
			}
		}
		mgr.HoldTurnsForClose()
		mgr.CaptureRunningForRestart()
		mgr.CutTurnsForClose()
		close(alpha.release)
		mgr.WaitForCutTurns()
		reg := providers.NewRegistry(protocol.DaemonConfig{})
		reg.Register(&recordingProvider{id: "alpha"})
		next, err := NewManager(st, reg)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if stopped {
			want = 0
		}
		if n := next.ResumeRecoveredSessions(""); n != want {
			t.Fatalf("stopped %v: %d sessions go on, want %d", stopped, n, want)
		}
		waitFor(t, "the session to be idle", func() bool { s, _ := next.Get(ag.ID); return s.Status == protocol.SessionStatusIdle })
	}
}

// A session that was to go on after a restart and cannot is over for whoever waits for it.
func TestWorkThatCannotGoOnAfterARestartIsOver(t *testing.T) {
	mgr, id := interruptTurn(t, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "msg-1", TurnID: "turn-1", Text: "half"})
	mgr.releaseContinuations(map[string]error{id: errors.New("no room")})
	if _, err := mgr.WaitForWork(t.Context(), id); err == nil || !strings.Contains(err.Error(), "no room") {
		t.Fatalf("err = %v", err)
	}
}

// A turn in a worker goes on without the daemon, so nobody says that it ended here. One that runs in the daemon is waited for.
func TestClosingDaemonDoesNotWaitForTurnsOfWorkers(t *testing.T) {
	mgr := newOpsTestManager(t)
	begin := func(start func(*sessionReporter) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool)) (context.Context, func(providers.TurnResult, error)) {
		t.Helper()
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, _, done, ok := start(&sessionReporter{m: mgr, sessionID: ag.ID, provider: "demo"})
		if !ok {
			t.Fatal("the turn did not start")
		}
		return ctx, done
	}
	worker, _ := begin(func(r *sessionReporter) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
		return r.ResumeAutonomousTurn("turn-worker")
	})
	if n := mgr.running.Load(); n != 0 {
		t.Fatalf("%d turns are waited for beside the one of the worker", n)
	}
	_, done := begin((*sessionReporter).StartAutonomousTurn)
	if n := mgr.running.Load(); n != 1 {
		t.Fatalf("%d turns are waited for, want the one in the daemon", n)
	}
	mgr.HoldTurnsForClose()
	mgr.CaptureRunningForRestart()
	mgr.CutTurnsForClose()
	if worker.Err() != nil {
		t.Fatal("the turn of the worker was stopped")
	}
	done(providers.TurnResult{}, errors.New("signal: killed"))
	if n := mgr.running.Load(); n != 0 {
		t.Fatalf("%d turns are waited for after the end", n)
	}
}

// slowHooks holds a turn before its agent gets the prompt.
type slowHooks struct {
	fakeHooks
	reached, release chan struct{}
	stopped          error
}

func (h *slowHooks) BeforeTurn(ctx context.Context, _ protocol.SessionSnapshot, _ string, prompt TurnPrompt) TurnPromptResult {
	close(h.reached)
	<-h.release
	h.stopped = ctx.Err()
	return TurnPromptResult{Text: prompt.Text}
}

// The next daemon sends the prompt of a turn that had not begun once more, unless this one says that the turn ended.
func TestClosingDaemonLeavesATurnThatHasNotBegun(t *testing.T) {
	alpha := &recordingProvider{id: "alpha"}
	mgr, _ := newRewindTestManager(t, alpha)
	h := &slowHooks{reached: make(chan struct{}), release: make(chan struct{})}
	mgr.SetLifecycleHooks(h)
	if _, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "one"}); err != nil {
		t.Fatal(err)
	}
	<-h.reached
	mgr.HoldTurnsForClose()
	mgr.CaptureRunningForRestart()
	mgr.CutTurnsForClose()
	close(h.release)
	mgr.WaitForCutTurns()
	if h.stopped != nil {
		t.Fatalf("the turn was stopped before its agent had the prompt: %v", h.stopped)
	}
}

// A command that waits for a session asks the next daemon again before that one has started the turn which goes on.
func TestWaitInTheNextDaemonIsForTheTurnThatGoesOn(t *testing.T) {
	mgr, id := interruptTurn(t, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "first"})
	done := make(chan protocol.WaitForFinishResponse, 1)
	go func() {
		res, err := mgr.WaitForQueuedMessage(t.Context(), id, "")
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	select {
	case res := <-done:
		t.Fatalf("the wait was over before the session went on: %+v", res)
	case <-time.After(200 * time.Millisecond):
	}
	mgr.ResumeRecoveredSessions("")
	select {
	case res := <-done:
		if res.LastMessage != "reply" || res.Canceled {
			t.Errorf("answer %q, canceled %v", res.LastMessage, res.Canceled)
		}
	case <-time.After(time.Minute):
		t.Fatal("the wait never ended")
	}
}
