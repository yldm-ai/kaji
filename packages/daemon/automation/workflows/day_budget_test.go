//go:build !js

package workflows

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A run that its trigger starts waits before it starts a session, as long as the budget of the day is used up. Its other steps, and the runs of the user, go on.
func TestTriggeredRunsWaitForTheBudgetOfTheDay(t *testing.T) {
	st := openStore(t)
	if err := st.SaveAutomationDay(time.Now().In(cronwake.Zone()).Format(time.DateOnly), map[string]any{"by": map[string]float64{protocol.AutomationByBot: 5}}); err != nil {
		t.Fatal(err)
	}
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	var limit atomic.Int64
	limit.Store(5)
	am.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{AutomationDailyMaxCostUSD: float64(limit.Load())}
	})
	eng, w := newTestEngine(t, st, am)
	var held []protocol.WorkflowRun
	for _, source := range []string{`
id: budget-steps
steps:
  - id: before
    kind: shell
    command: echo before
  - id: work
    kind: session
    provider: demo
    prompt: "hello"
`, `
id: budget-states
initial: work
max_runtime: 1h
states:
  work:
    provider: demo
    prompt: "hello"
    on:
      ok: done
`} {
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: source})
		if err != nil {
			t.Fatal(err)
		}
		mine, err := eng.Run(wf.ID, t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		w.waitFor(t, mine.ID, func(r protocol.WorkflowRun) bool { return r.Status == "completed" })
		run, err := eng.RunFor(protocol.AutomationByWorkflow, wf.ID, t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, run)
	}
	w.waitFor(t, held[0].ID, func(r protocol.WorkflowRun) bool { return r.Steps[0].Status == "completed" })
	for deadline := time.Now().Add(5 * time.Second); !eng.Parked(held[0].ID) || !eng.Parked(held[1].ID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the runs do not wait")
		}
	}
	if n := len(am.List("", true)); n != 2 {
		t.Fatalf("%d sessions, want those of the user's two runs", n)
	}
	limit.Store(50)
	am.AutomationLimitChanged()
	for _, run := range held {
		done := w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return r.Status == "completed" })
		last := done.Steps[len(done.Steps)-1]
		if snap, _ := am.Get(last.SessionID); snap.Labels[protocol.LabelAutomation] != protocol.AutomationByWorkflow {
			t.Fatalf("the session of %s is not of an automation: %v", done.WorkflowID, snap.Labels)
		}
	}
}
