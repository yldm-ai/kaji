//go:build !js

package schedule

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A run that comes due once the budget of the day is used up runs when automations go on. The user can start one before.
func TestDueRunsWaitForTheBudgetOfTheDay(t *testing.T) {
	f := newFixture(t)
	today := time.Now().In(cronwake.Zone())
	if err := f.st.SaveAutomationDay(today.Format(time.DateOnly), map[string]any{"by": map[string]float64{protocol.AutomationByBot: 5}}); err != nil {
		t.Fatal(err)
	}
	var limit atomic.Int64
	limit.Store(5)
	f.sessions.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{AutomationDailyMaxCostUSD: float64(limit.Load())}
	})
	f.sessions.SetAutomationSpendListener(func(bool) { f.runner.AutomationSpendChanged() })
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "hello", Cwd: t.TempDir(), Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}

	f.runner.fire(sc.ID)
	got, err := f.runner.Get(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d := got.Deferred; got.RunCount != 0 || d == nil || d.LastReason != protocol.ScheduleDeferDayBudget || !d.RetryAt.Equal(protocol.DayEnd(today)) {
		t.Fatalf("a due run over the budget: runs %d, deferral %+v", got.RunCount, d)
	}
	if rt := f.runner.Runtime(); rt.SlotsInUse != 0 || rt.Spend == nil || rt.Spend.SpentUSD != 5 || rt.Spend.StoppedUntil == nil {
		t.Fatalf("runtime: %+v, spend %+v", rt, rt.Spend)
	}

	run, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.LastStatus != "" })
	if snap, _ := f.sessions.Get(run.SessionID); snap.Labels[protocol.LabelAutomation] != "" {
		t.Fatalf("a run of the user counts as an automation: %v", snap.Labels)
	}

	f.runner.fire(sc.ID)
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Deferred != nil })
	limit.Store(9)
	f.sessions.AutomationLimitChanged()
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 && s.Deferred == nil })
	automatic := 0
	for _, r := range f.runs(t, sc.ID) {
		if snap, _ := f.sessions.Get(r.SessionID); snap.Labels[protocol.LabelAutomation] == protocol.AutomationBySchedule {
			automatic++
		}
	}
	if automatic != 1 {
		t.Fatalf("%d of two runs count as an automation, want the one that came due", automatic)
	}
}
