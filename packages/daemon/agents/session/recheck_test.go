//go:build !js

package session

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// endedAgentProvider counts how often the agent of a session is ended.
type endedAgentProvider struct {
	*scriptedProvider
	closed atomic.Int32
}

func (p *endedAgentProvider) CloseSession(string) { p.closed.Add(1) }

func (p *endedAgentProvider) ID() string { return "closing" }

func recheckBench(t *testing.T) (*Manager, *endedAgentProvider, func(needs ...protocol.SessionNeed) protocol.SessionSnapshot) {
	t.Helper()
	mgr, sp, _ := newOrchestrationManager(t)
	p := &endedAgentProvider{scriptedProvider: sp}
	mgr.getRegistry().Register(p)
	return mgr, p, func(needs ...protocol.SessionNeed) protocol.SessionSnapshot {
		t.Helper()
		a, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "closing"}, Prompt: "work"})
		if err != nil {
			t.Fatal(err)
		}
		waitSettled(t, mgr, a.ID)
		if len(needs) > 0 {
			if _, err := mgr.ReportProgress(protocol.SessionProgressReport{SessionID: a.ID, Phase: protocol.PhaseBlocked, Needs: needs}); err != nil {
				t.Fatal(err)
			}
		}
		a, _ = mgr.Get(a.ID)
		return a
	}
}

func TestRecheckAsksASessionThatStillWaits(t *testing.T) {
	mgr, p, start := recheckBench(t)
	a := start(protocol.SessionNeed{Kind: protocol.NeedApproval, Text: "May I run the deploy again?"})
	recheck := func(after time.Duration) bool {
		t.Helper()
		did, err := mgr.Recheck(a.ID, time.Now().Add(after), 2*time.Hour, nil)
		if err != nil {
			t.Fatal(err)
		}
		waitSettled(t, mgr, a.ID)
		return did
	}
	if recheck(time.Hour) {
		t.Fatal("asked before the time has passed")
	}
	if !recheck(3*time.Hour) || p.closed.Load() != 0 {
		t.Fatalf("not asked, or the agent ended %d times for an approval", p.closed.Load())
	}
	reqs := p.requestsFor(a.ID)
	if last := reqs[len(reqs)-1].Prompt; !strings.Contains(last, "May I run the deploy again?") || !strings.Contains(last, `kind="recheck"`) {
		t.Fatalf("prompt: %s", last)
	}
	// A turn that says nothing about the need leaves the session waiting.
	got, _ := mgr.Get(a.ID)
	if protocol.SessionHookState(got) != protocol.HookStateNeedsInput || got.Progress.Recheck == nil || got.Progress.Recheck.Times != 1 {
		t.Fatalf("after a recheck: %s, %+v", protocol.SessionHookState(got), got.Progress)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, a.ID)
	if got, _ = mgr.Get(a.ID); protocol.SessionHookState(got) != protocol.HookStateDone || recheck(1000*time.Hour) {
		t.Fatalf("after an answer: %s", protocol.SessionHookState(got))
	}
}

func TestRecheckRestartsAnAgentWithoutCredentials(t *testing.T) {
	mgr, p, start := recheckBench(t)
	a := start(protocol.SessionNeed{Kind: protocol.NeedCredentials, Text: "write access"})
	if did, err := mgr.Recheck(a.ID, time.Now().Add(3*time.Hour), 2*time.Hour, nil); !did || err != nil || p.closed.Load() != 1 {
		t.Fatalf("did = %v, %v, ended %d times", did, err, p.closed.Load())
	}
	if got := waitSettled(t, mgr, a.ID); got.Progress.Recheck == nil || !got.Progress.Recheck.Restarted {
		t.Errorf("the restart is not noted: %+v", got.Progress)
	}

	// So is one whose turn failed because the sign-in was refused, but not one that failed for another reason.
	for text, want := range map[string]bool{"401 Unauthorized: token expired": true, "the file is too large": false} {
		b := start()
		p.failWith(b.ID, &providers.SignInError{Message: text})
		if !want {
			p.failWith(b.ID, errors.New(text))
		}
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: b.ID, Text: "go on"}); err != nil {
			t.Fatal(err)
		}
		if got := waitSettled(t, mgr, b.ID); got.Status != protocol.SessionStatusError {
			t.Fatalf("%s: %+v", text, got)
		}
		p.failWith(b.ID, nil)
		if did, err := mgr.Recheck(b.ID, time.Now().Add(3*time.Hour), 2*time.Hour, nil); did != want || err != nil {
			t.Errorf("%s: rechecked = %v, %v", text, did, err)
		}
		if got := waitSettled(t, mgr, b.ID); want && got.Status != protocol.SessionStatusIdle {
			t.Errorf("%s: after the recheck %s", text, got.Status)
		}
	}
}

// An open question is a real one, and a mark without one is taken back.
func TestOpenRequestsAreNotRechecked(t *testing.T) {
	mgr, _, start := recheckBench(t)
	a := start(protocol.SessionNeed{Kind: protocol.NeedInput, Text: "the name"})
	la, _ := mgr.lookup(a.ID)
	now := time.Now().UTC()
	la.mu.Lock()
	la.snap.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q", SessionID: a.ID, CreatedAt: now}}
	la.snap.AttentionRequired, la.snap.AttentionReason, la.snap.AttentionTimestamp = true, "permission", &now
	la.mu.Unlock()
	did, err := mgr.Recheck(a.ID, now.Add(1000*time.Hour), 2*time.Hour, nil)
	expired, err2 := mgr.ExpireRequest(a.ID)
	if did || expired || err != nil || err2 != nil {
		t.Fatalf("an open question: rechecked = %v, taken back = %v, %v, %v", did, expired, err, err2)
	}
	la.mu.Lock()
	la.snap.PendingQuestions, la.snap.Progress = nil, nil
	la.mu.Unlock()
	if expired, err := mgr.ExpireRequest(a.ID); !expired || err != nil {
		t.Fatalf("taken back = %v, %v", expired, err)
	}
	if got, _ := mgr.Get(a.ID); protocol.SessionHookState(got) != protocol.HookStateDone || got.Finish == nil {
		t.Errorf("state %s, %+v", protocol.SessionHookState(got), got.Finish)
	}
}

func TestReconcileStaleWaitingInput(t *testing.T) {
	mgr, _, start := recheckBench(t)
	now := time.Now().UTC()

	// Stale cut-turn LastError on an idle session reconciles to done after the threshold, not before.
	cut := start()
	la, _ := mgr.lookup(cut.ID)
	la.mu.Lock()
	la.snap.LastError = protocol.TurnCutByExitText
	la.snap.Finish = nil
	la.snap.UpdatedAt = now.Add(-25 * time.Hour)
	la.mu.Unlock()
	if protocol.SessionHookState(la.snap) != protocol.HookStateWaitingInput {
		t.Fatalf("cut session state = %s, want waiting_input", protocol.SessionHookState(la.snap))
	}
	if settled, err := mgr.ReconcileStaleWaitingInput(cut.ID, now, 30*time.Hour, true); settled || err != nil {
		t.Fatalf("before threshold: settled = %v, %v", settled, err)
	}
	if settled, err := mgr.ReconcileStaleWaitingInput(cut.ID, now, StaleWaitingInputAfter, true); !settled || err != nil {
		t.Fatalf("after threshold: settled = %v, %v", settled, err)
	}
	if got, _ := mgr.Get(cut.ID); protocol.SessionHookState(got) != protocol.HookStateDone || got.LastError != "" || got.Finish == nil {
		t.Errorf("after reconciling cut turn: state=%s lastError=%q finish=%+v", protocol.SessionHookState(got), got.LastError, got.Finish)
	}

	// Stale unused session (LastSequence == 0) with no question archives when archiveUnused is true.
	unused, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "closing"}})
	if err != nil {
		t.Fatal(err)
	}
	la, _ = mgr.lookup(unused.ID)
	la.mu.Lock()
	la.snap.CreatedAt = now.Add(-25 * time.Hour)
	la.snap.UpdatedAt = now.Add(-25 * time.Hour)
	la.mu.Unlock()
	if settled, err := mgr.ReconcileStaleWaitingInput(unused.ID, now, StaleWaitingInputAfter, false); settled || err != nil {
		t.Fatalf("archiveUnused=false: settled = %v, %v", settled, err)
	}
	if settled, err := mgr.ReconcileStaleWaitingInput(unused.ID, now, StaleWaitingInputAfter, true); !settled || err != nil {
		t.Fatalf("archiveUnused=true: settled = %v, %v", settled, err)
	}
	if got, _ := mgr.Get(unused.ID); !got.Archived || protocol.SessionHookState(got) != protocol.HookStateArchived {
		t.Errorf("after archiving stale unused session: archived=%v state=%s", got.Archived, protocol.SessionHookState(got))
	}

	// A session with an open question or reported need is never cleared as stale waiting_input.
	asked := start(protocol.SessionNeed{Kind: protocol.NeedInput, Text: "Which branch?"})
	la, _ = mgr.lookup(asked.ID)
	la.mu.Lock()
	la.snap.UpdatedAt = now.Add(-48 * time.Hour)
	la.mu.Unlock()
	if settled, err := mgr.ReconcileStaleWaitingInput(asked.ID, now, StaleWaitingInputAfter, true); settled || err != nil {
		t.Fatalf("session with reported need: settled = %v, %v", settled, err)
	}
	if got, _ := mgr.Get(asked.ID); protocol.SessionHookState(got) != protocol.HookStateNeedsInput {
		t.Errorf("reported need state changed to %s", protocol.SessionHookState(got))
	}
}

// archivedIDs are lifecycle hooks that remember which sessions were archived.
type archivedIDs struct {
	*fakeHooks
	mu  sync.Mutex
	ids []string
}

func (h *archivedIDs) Archived(snap protocol.SessionSnapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ids = append(h.ids, snap.ID)
}

// A session that the daemon puts away was not used, so it keeps its place in the lists, and plugins hear that it was archived as they do of every other session.
func TestReconciledSessionsAreArchivedLikeOthers(t *testing.T) {
	mgr, _, start := recheckBench(t)
	hooks := &archivedIDs{fakeHooks: &fakeHooks{}}
	mgr.SetLifecycleHooks(hooks)
	now := time.Now().UTC()
	old := now.Add(-25 * time.Hour)
	unused, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "closing"}})
	if err != nil {
		t.Fatal(err)
	}
	cut := start()
	for id, lastError := range map[string]string{unused.ID: "", cut.ID: protocol.TurnCutByExitText} {
		la, _ := mgr.lookup(id)
		la.mu.Lock()
		la.snap.UpdatedAt, la.snap.LastError, la.snap.Finish = old, lastError, nil
		la.mu.Unlock()
		if settled, err := mgr.ReconcileStaleWaitingInput(id, now, StaleWaitingInputAfter, true); !settled || err != nil {
			t.Fatalf("%s: settled = %v, %v", id, settled, err)
		}
		if got, _ := mgr.Get(id); !got.UpdatedAt.Equal(old) {
			t.Errorf("%s: updated at %s, but nobody used it since %s", id, got.UpdatedAt, old)
		}
	}
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	if !slices.Equal(hooks.ids, []string{unused.ID}) {
		t.Errorf("hooks heard of %v, want only the archived %s", hooks.ids, unused.ID)
	}
}

// A goal that a limit holds goes on when the user raises the limit, however long that takes.
func TestReconcileLeavesAGoalThatALimitHolds(t *testing.T) {
	mgr, p, start := recheckBench(t)
	now := time.Now().UTC()
	a := start()
	one, five := 1.0, 5.0
	la, _ := mgr.lookup(a.ID)
	la.mu.Lock()
	la.snap.Goal = &protocol.SessionGoal{Objective: "make it green", Status: protocol.GoalActive}
	la.snap.Limits = &protocol.SessionLimits{MaxCostUSD: &one, CostUsedUSD: 1, Stop: &protocol.TurnLimit{StopID: "lim-1", Kind: protocol.LimitCostCap}}
	la.snap.UpdatedAt, la.snap.Finish = now.Add(-25*time.Hour), nil
	la.mu.Unlock()
	if got, _ := mgr.Get(a.ID); protocol.SessionHookState(got) != protocol.HookStateWaitingInput {
		t.Fatalf("a goal that a limit holds: state = %s", protocol.SessionHookState(got))
	}
	settled, err := mgr.ReconcileStaleWaitingInput(a.ID, now, StaleWaitingInputAfter, true)
	got, _ := mgr.Get(a.ID)
	if settled || err != nil || got.Limits.Stop == nil {
		t.Errorf("settled = %v, %v; stop %+v", settled, err, got.Limits.Stop)
	}
	asked := len(p.requestsFor(a.ID))
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: a.ID, MaxCostUSD: &five}, ""); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); len(p.requestsFor(a.ID)) == asked; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the goal does not go on after the limit was raised")
		}
	}
	if _, err := mgr.ClearGoal(a.ID); err != nil {
		t.Fatal(err)
	}
}
