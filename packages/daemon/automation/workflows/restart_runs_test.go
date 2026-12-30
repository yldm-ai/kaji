//go:build !js

package workflows

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A step whose session stopped at the usage limit goes on at the reset, so the run waits for it.
func TestStepWaitsForTheUsageLimit(t *testing.T) {
	for _, src := range []string{`
id: steps
steps:
  - id: ask
    kind: session
    provider: demo
    prompt: simulate the usage limit
`, `
id: states
initial: ask
states:
  ask:
    kind: session
    provider: demo
    prompt: simulate the usage limit
    on:
      ok:
        terminal: done
      error:
        terminal: failed
`} {
		st := openStore(t)
		am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		eng, w := newTestEngine(t, st, am)
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
		if err != nil {
			t.Fatal(err)
		}
		run, err := eng.Run(wf.ID, t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		sessionID := w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return len(r.Steps) > 0 && r.Steps[0].SessionID != "" }).Steps[0].SessionID
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, waiting := am.PendingResume(sessionID); waiting {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the demo turn never stopped at its usage limit")
			}
		}
		time.Sleep(300 * time.Millisecond)
		got, _, err := st.GetWorkflowRun(run.ID)
		if err != nil || got.Status != "running" {
			t.Errorf("%s: while its session waits for the limit the run is %s (%s)", wf.ID, got.Status, got.Error)
			continue
		}
		off := false
		if _, err := am.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: sessionID, AutoResume: &off}); err != nil {
			t.Fatal(err)
		}
		if got := w.waitFor(t, run.ID, finished); got.Status != "failed" {
			t.Errorf("%s: after the wait was given up = %+v", wf.ID, got)
		}
	}
}

// A session step whose turn a closing daemon ended waits for the continuation, and does not take what was said until then for the result.
func TestStepGoesOnWithTheTurnAfterARestart(t *testing.T) {
	for _, src := range []string{`
id: steps
steps:
  - id: ask
    kind: session
    provider: demo
    prompt: hello
`, `
id: states
initial: ask
states:
  ask:
    kind: session
    provider: demo
    prompt: hello
    on:
      ok:
        terminal: done
      error:
        terminal: failed
`} {
		st := openStore(t)
		dir := t.TempDir()
		eng, _ := newTestEngine(t, st, nil)
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
		if err != nil {
			t.Fatal(err)
		}
		eng.Close()
		started := time.Now().Add(-time.Minute).UTC()
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", Cwd: dir, Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", Labels: map[string]string{"resume_on_startup": "true"}}); err != nil {
			t.Fatal(err)
		}
		run := protocol.WorkflowRun{ID: "wfrun-1", WorkflowID: wf.ID, Status: "running", Cwd: dir, StartedAt: started, Steps: []protocol.WorkflowStepRun{{StepID: "ask", Kind: "session", Status: "running", SessionID: "se-1", StartedAt: started}}}
		if wf.ID == "states" {
			run.CurrentState, run.LoopCounts = "ask", map[string]int{"ask": 1}
		}
		if err := st.SaveWorkflowRun(run); err != nil {
			t.Fatal(err)
		}
		am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		next, w := newTestEngine(t, st, am)
		next.RecoverStepRuns()
		time.Sleep(300 * time.Millisecond)
		if got, _, err := st.GetWorkflowRun(run.ID); err != nil || got.FinishedAt != nil {
			t.Errorf("%s: before the turn goes on the run is %s (%s), %v", wf.ID, got.Status, got.Error, err)
			continue
		}
		am.ResumeRecoveredSessions("hello")
		if got := w.waitFor(t, run.ID, finished); got.Status == "failed" || got.Steps[0].Output == "" {
			t.Errorf("%s: after the turn = %+v", wf.ID, got)
		}
		if all := am.List("", true); len(all) != 1 {
			t.Errorf("%s: %d sessions for one step", wf.ID, len(all))
		}
	}
}
