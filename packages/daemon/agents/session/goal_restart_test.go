//go:build !js

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// afterRestart opens a manager on a database in which a previous daemon left snap.
func afterRestart(t *testing.T, p *goalProvider, snap protocol.SessionSnapshot, held bool) *Manager {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	snap.Cwd, snap.Provider = t.TempDir(), "goal-test"
	if _, err := st.SaveSession(snap); err != nil {
		t.Fatal(err)
	}
	if held {
		if err := st.AddRestartHeldSession(snap.ID); err != nil {
			t.Fatal(err)
		}
	}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

// An update waits for the end of a goal's turn and holds the next one, which the daemon after the update starts.
func TestGoalGoesOnAfterAnUpdateBetweenItsTurns(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"complete"}}
	mgr := afterRestart(t, p, protocol.SessionSnapshot{ID: "se-goal", Status: protocol.SessionStatusIdle, Goal: &protocol.SessionGoal{Objective: "Ship", Status: protocol.GoalActive, StartedAt: time.Now(), Turns: 1}}, true)
	mgr.ResumeHeldTurns()
	waitSession(t, mgr, "se-goal", func(s protocol.SessionSnapshot) bool { return s.Goal == nil })
}

// A goal turn that a closing daemon ended goes on in the next one, and so does its goal.
func TestGoalGoesOnAfterAnUpdateDuringItsTurn(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"complete"}}
	mgr := afterRestart(t, p, protocol.SessionSnapshot{ID: "se-goal", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", Labels: map[string]string{resumeOnStartupLabel: "true"}, Goal: &protocol.SessionGoal{Objective: "Ship", Status: protocol.GoalActive, StartedAt: time.Now(), Turns: 1, RunID: "turn-1"}}, false)
	mgr.ResumeRecoveredSessions("")
	waitSession(t, mgr, "se-goal", func(s protocol.SessionSnapshot) bool { return s.Goal == nil })
	if got := p.received(); len(got) != 2 || strings.HasPrefix(got[0], "[Goal]") || !strings.HasPrefix(got[1], "[Goal] Turn 2") {
		t.Fatalf("prompts after the restart = %q", got)
	}
}

// A goal turn that had not begun gets its directive again, and does not count twice.
func TestGoalTurnThatNeverBeganStartsAfterAnUpdate(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"complete"}}
	mgr, id := cutGoalTurn(t, p)
	mgr.ResumeRecoveredSessions("")
	waitSession(t, mgr, id, func(s protocol.SessionSnapshot) bool { return s.Goal == nil })
	if got := p.received(); len(got) != 1 || got[0] != "[Goal] Turn 1. Ship" {
		t.Fatalf("prompts after the restart = %q", got)
	}
}

// cutGoalTurn returns the manager after an update that cut the first turn of a goal before the agent did anything in it.
func cutGoalTurn(t *testing.T, p *goalProvider) (*Manager, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	snap, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-goal", Cwd: t.TempDir(), Provider: "goal-test", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", Labels: map[string]string{resumeOnStartupLabel: "true"}, Goal: &protocol.SessionGoal{Objective: "Ship", Status: protocol.GoalActive, StartedAt: time.Now(), Turns: 1, RunID: "turn-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{Type: protocol.TimelineGoalTurn, ID: "goal-1", TurnID: "turn-1", Text: "[Goal] Turn 1. Ship", Goal: &protocol.TimelineGoal{Objective: "Ship", Turn: 1}}); err != nil {
		t.Fatal(err)
	}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr, snap.ID
}

// A continuation that cannot be sent at the reset, because the session is being copied to another host just then, is tried again.
func TestUsageLimitContinuationThatFailsIsTriedAgain(t *testing.T) {
	useResumeGrace(t, 0)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetAt: time.Now().Add(time.Hour)}
	mgr := newLimitManager(t, st, p)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.UsageLimit.WaitingForReset() })
	if err := mgr.BeginMove(ag.ID, waiting.LastSequence); err != nil {
		t.Fatal(err)
	}
	if err := mgr.resumeAfterUsageLimit(ag.ID, waiting.UsageLimit.RunID, false); err == nil {
		t.Fatal("a session that is being copied took the prompt")
	}
	if _, waits := mgr.PendingResume(ag.ID); !waits {
		t.Fatal("the session does not wait for its continuation any more, and nothing says so")
	}
	if _, err := mgr.EndMove(ag.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := mgr.resumeAfterUsageLimit(ag.ID, waiting.UsageLimit.RunID, false); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusIdle && len(p.received()) == 2
	})
}

// "Resume now" that cannot be sent leaves the session waiting for the reset, as it did before.
func TestResumeNowThatFailsKeepsTheContinuation(t *testing.T) {
	useResumeGrace(t, 0)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetAt: time.Now().Add(time.Hour)}
	mgr := newLimitManager(t, st, p)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	limited := waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.UsageLimit.WaitingForReset() })
	for _, auto := range []bool{true, false} {
		if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, AutoResume: &auto}); err != nil {
			t.Fatal(err)
		}
		if err := mgr.BeginMove(ag.ID, limited.LastSequence); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, ResumeNow: true}); err == nil {
			t.Fatal("a session that is being copied took the prompt")
		}
		if _, err := mgr.EndMove(ag.ID, "", ""); err != nil {
			t.Fatal(err)
		}
		snap, _ := mgr.Get(ag.ID)
		if snap.UsageLimit == nil || snap.UsageLimit.AutoResume != auto {
			t.Fatalf("armed %v before, the limit is %+v after", auto, snap.UsageLimit)
		}
		la, _ := mgr.lookup(ag.ID)
		la.mu.Lock()
		armed := la.usage.timer != nil
		la.mu.Unlock()
		if armed != auto {
			t.Fatalf("a timer runs: %v, want %v", armed, auto)
		}
	}
	if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, ResumeNow: true}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusIdle && len(p.received()) == 2
	})
}
