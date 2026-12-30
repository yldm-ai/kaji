//go:build !js

package session

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scriptedChecks answers the checks of goals one after another, the last answer again and again.
func scriptedChecks(m *Manager, results ...GoalCheckResult) *atomic.Int32 {
	var ran atomic.Int32
	m.SetGoalCheckRunner(func(context.Context, protocol.SessionSnapshot, string) GoalCheckResult {
		return results[min(int(ran.Add(1)), len(results))-1]
	})
	return &ran
}

// blockingCheck runs until its context ends, and tells when it began.
func blockingCheck(m *Manager) (began chan struct{}) {
	began = make(chan struct{}, 8)
	m.SetGoalCheckRunner(func(ctx context.Context, _ protocol.SessionSnapshot, _ string) GoalCheckResult {
		began <- struct{}{}
		<-ctx.Done()
		return GoalCheckResult{ExitCode: -1}
	})
	return began
}

func always(verdict string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = verdict
	}
	return out
}

func setCheckedGoal(t *testing.T, m *Manager, id string) {
	t.Helper()
	if _, err := m.SetGoal(protocol.SessionGoalSetRequest{SessionID: id, Objective: "Ship", Check: " make test "}); err != nil {
		t.Fatal(err)
	}
}

// achievedGoal waits for the divider of the completed goal, which is written after the end of the goal is announced.
func achievedGoal(t *testing.T, st *store.Store, id string) *protocol.TimelineGoal {
	t.Helper()
	var goal *protocol.TimelineGoal
	waitFor(t, "the divider for the goal", func() bool {
		rows, _, _, err := st.FetchTimeline(id, 0, 100, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Item.Type == protocol.TimelineGoalAchieved {
				goal = r.Item.Goal
			}
		}
		return goal != nil
	})
	return goal
}

func TestGoalIsCompleteOnceItsCheckPasses(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"continue", "complete", "complete"}}
	m, st, ag := newGoalManager(t, p)
	ran := scriptedChecks(m, GoalCheckResult{ExitCode: 2, Output: "login_test.go:9: want 1\n"}, GoalCheckResult{})
	setCheckedGoal(t, m, ag.ID)
	waitSession(t, m, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal == nil && s.Status == protocol.SessionStatusIdle
	})
	if n := ran.Load(); n != 2 {
		t.Fatalf("%d checks ran, want one for each report of completion", n)
	}
	got := p.received()
	if len(got) != 3 || !strings.Contains(got[0], "\n\nmake test\n\n") || strings.Contains(got[1], "<check-output>") {
		t.Fatalf("prompts %q", got)
	}
	for _, want := range []string{"<check-output>\nlogin_test.go:9: want 1\n</check-output>", "failed with exit code 2"} {
		if !strings.Contains(got[2], want) {
			t.Errorf("the turn after the failed check lacks %q: %s", want, got[2])
		}
	}
	goal := achievedGoal(t, st, ag.ID)
	if goal.Check != "make test" {
		t.Errorf("the divider does not name the check: %+v", goal)
	}
}

func TestGoalWaitsForAPersonAfterThreeFailedChecks(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 10)}
	m, _, ag := newGoalManager(t, p)
	ran := scriptedChecks(m, GoalCheckResult{ExitCode: 1, Output: "bad"})
	setCheckedGoal(t, m, ag.ID)
	snap := waitSession(t, m, ag.ID, settled(protocol.GoalBlocked))
	if g := snap.Goal; ran.Load() != 3 || g.CheckFailures != 3 || g.CheckOutput != "bad" || !strings.Contains(g.LastReason, "3 times in a row") {
		t.Fatalf("after %d checks: %+v", ran.Load(), g)
	}
	// Whoever resumes it took part, so the count starts over.
	resume := false
	if _, err := m.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID, Paused: &resume}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, m, ag.ID, func(s protocol.SessionSnapshot) bool { return ran.Load() == 6 && settled(protocol.GoalBlocked)(s) })
	// So does a message, though only a resume lets the goal go on.
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "try the other way"}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, m, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal.CheckFailures == 0 && settled(protocol.GoalBlocked)(s)
	})
	if n := ran.Load(); n != 6 {
		t.Fatalf("%d checks after a message to a goal that waits", n)
	}
}

func TestGoalCheckWithoutAVerdictAsksAPerson(t *testing.T) {
	for name, c := range map[string]struct {
		res    GoalCheckResult
		reason string
	}{
		"out of time":     {GoalCheckResult{ExitCode: -1, Unfinished: protocol.ArenaCheckTimedOut}, "ran out of time"},
		"did not start":   {GoalCheckResult{ExitCode: -1, Unfinished: protocol.ArenaCheckNotStarted}, "could not start"},
		"missing command": {GoalCheckResult{ExitCode: 127}, "exit code 127"},
	} {
		t.Run(name, func(t *testing.T) {
			p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5)}
			m, _, ag := newGoalManager(t, p)
			ran := scriptedChecks(m, c.res)
			setCheckedGoal(t, m, ag.ID)
			snap := waitSession(t, m, ag.ID, settled(protocol.GoalBlocked))
			if !strings.Contains(snap.Goal.LastReason, c.reason) || snap.Goal.CheckFailures != 0 || ran.Load() != 1 || len(p.received()) != 1 {
				t.Fatalf("after %d checks: %+v", ran.Load(), snap.Goal)
			}
		})
	}
}

func TestStopDuringAGoalCheckPausesTheGoal(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5)}
	m, _, ag := newGoalManager(t, p)
	began := blockingCheck(m)
	setCheckedGoal(t, m, ag.ID)
	<-began
	// The session is at work, so a message waits.
	snap, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "and the docs"})
	if err != nil || snap.Status != protocol.SessionStatusRunning || len(snap.QueuedMessages) != 1 || snap.Activity != protocol.ActivityTesting {
		t.Fatalf("during the check: %+v %v", snap, err)
	}
	if err := m.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	snap = waitSession(t, m, ag.ID, settled(protocol.GoalPaused))
	if snap.Goal.CheckFailures != 0 {
		t.Fatalf("a stopped check counts as failed: %+v", snap.Goal)
	}
}

func TestClearingAGoalEndsItsCheck(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5)}
	m, _, ag := newGoalManager(t, p)
	began := blockingCheck(m)
	setCheckedGoal(t, m, ag.ID)
	<-began
	if _, err := m.ClearGoal(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitSession(t, m, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal == nil && s.Status == protocol.SessionStatusIdle
	})
}

func TestAnotherCheckReplacesTheOneThatRuns(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5)}
	m, _, ag := newGoalManager(t, p)
	began := blockingCheck(m)
	setCheckedGoal(t, m, ag.ID)
	<-began
	ran := scriptedChecks(m, GoalCheckResult{})
	check := "make lint"
	if _, err := m.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID, Check: &check}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, m, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal == nil && s.Status == protocol.SessionStatusIdle
	})
	if got := p.received(); ran.Load() != 1 || !strings.Contains(got[len(got)-1], "make lint") {
		t.Fatalf("%d checks after the change, prompts %q", ran.Load(), got)
	}
}

// TestAgentThatGoesOnOutdatesItsCheck takes up a turn that the agent begins by itself while the check of its goal runs.
func TestAgentThatGoesOnOutdatesItsCheck(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5)}
	m, _, ag := newGoalManager(t, p)
	began := blockingCheck(m)
	setCheckedGoal(t, m, ag.ID)
	<-began
	ran := scriptedChecks(m, GoalCheckResult{})
	_, sink, done, ok := m.startAutonomousTurn(ag.ID, "turn-own")
	if !ok {
		t.Fatal("the agent's own turn was refused")
	}
	if snap, _ := m.Get(ag.ID); snap.Goal == nil || snap.Goal.Status != protocol.GoalActive || snap.ActiveTurnID != "turn-own" {
		t.Fatalf("during the agent's own turn: %+v", snap.Goal)
	}
	sink.OnAssistantDelta("The build is done.")
	done(providers.TurnResult{}, nil)
	waitSession(t, m, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal == nil && s.Status == protocol.SessionStatusIdle
	})
	if ran.Load() != 1 {
		t.Fatalf("%d checks after the agent's own turn", ran.Load())
	}
}

// closeDuringCheck does what a daemon that closes does to a session whose check runs.
func closeDuringCheck(t *testing.T, m *Manager, id string) {
	t.Helper()
	m.HoldTurnsForClose()
	m.CaptureRunningForRestart()
	la, _ := m.lookup(id)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		la.mu.Lock()
		over := la.goal.stopCheck == nil
		la.mu.Unlock()
		if over {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the check goes on in a daemon that closes")
		}
	}
}

// TestClosingDaemonLeavesTheTurnOfACheck lets the next daemon go on with a goal whose check the end of this one cut.
func TestClosingDaemonLeavesTheTurnOfACheck(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5)}
	m, st, ag := newGoalManager(t, p)
	began := blockingCheck(m)
	setCheckedGoal(t, m, ag.ID)
	<-began
	closeDuringCheck(t, m, ag.ID)
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	next, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	ran := scriptedChecks(next, GoalCheckResult{})
	if snap, _ := next.Get(ag.ID); snap.Goal == nil || snap.Goal.Status != protocol.GoalActive {
		t.Fatalf("after the restart: %+v", snap.Goal)
	}
	// The agent is told to go on and answers without a verdict, so the goal's next turn reports completion again.
	next.ResumeRecoveredSessions("")
	waitSession(t, next, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal == nil && s.Status == protocol.SessionStatusIdle
	})
	if ran.Load() != 1 {
		t.Fatalf("%d checks after the restart", ran.Load())
	}
}

// workerGoals runs the turns of a goalProvider as a worker does, which keeps the outcome of a turn until it is stored.
type workerGoals struct {
	*goalProvider
	stored *atomic.Int32
}

func (p workerGoals) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.goalProvider.RunTurn(ctx, req, sink)
	res.Settle = func() { p.stored.Add(1) }
	return res, err
}

// keptGoalTurn is the worker of a goal turn after the daemon that started it went away: it plays the turn again from the start.
type keptGoalTurn struct {
	survivingTurn
	p workerGoals
}

func (h keptGoalTurn) ResumeTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	req.Prompt = "[Goal]"
	return h.p.RunTurn(ctx, req, sink)
}

// TestCheckStartsOverForATurnInAWorker lets the next daemon end the same turn, whose check the end of this one cut, and count it once.
func TestCheckStartsOverForATurnInAWorker(t *testing.T) {
	p := workerGoals{&goalProvider{Provider: providers.NewMockProvider(), verdicts: always("complete", 5), tokens: 100}, new(atomic.Int32)}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	start := func(host providers.SessionHost) *Manager {
		reg := providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host)
		reg.Register(p)
		m, err := NewManager(st, reg)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := start(nil)
	ag, err := m.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "goal-test"}})
	if err != nil {
		t.Fatal(err)
	}
	began := blockingCheck(m)
	setCheckedGoal(t, m, ag.ID)
	<-began
	snap, _ := m.Get(ag.ID)
	closeDuringCheck(t, m, ag.ID)
	if n := p.stored.Load(); n != 0 {
		t.Fatal("the worker was told to forget a turn that is not over")
	}
	next := start(keptGoalTurn{survivingTurn{turnID: snap.ActiveTurnID}, p})
	ran := scriptedChecks(next, GoalCheckResult{})
	next.ReattachSessions()
	waitSession(t, next, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Goal == nil && s.Status == protocol.SessionStatusIdle
	})
	if g := achievedGoal(t, st, ag.ID); g.Turns != 1 || g.TokensUsed != 100 || ran.Load() != 1 {
		t.Fatalf("after %d checks: %+v", ran.Load(), g)
	}
}
