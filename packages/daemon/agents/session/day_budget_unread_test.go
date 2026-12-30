//go:build !js

package session

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What was spent today before the daemon started counts even when it could not be read at first, and is never overwritten by what came after.
func TestSpendingThatCouldNotBeReadIsNotLost(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	clock := &dayClock{at: newDayBudgetTest(t, 1).clock.now()}
	start := func() *Manager {
		t.Helper()
		m, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		m.day.now = clock.now
		m.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{AutomationDailyMaxCostUSD: 1} })
		return m
	}
	m := start()
	m.noteAutomationCost(protocol.AutomationByBot, 0.6)
	m.endAutomationTurn(protocol.AutomationByBot, "limit-test", "one", true)

	exec(`ALTER TABLE automation_days RENAME TO automation_days_away`)
	m = start()
	m.noteAutomationCost(protocol.AutomationByBot, 0.1)
	exec(`ALTER TABLE automation_days_away RENAME TO automation_days`)
	m.noteAutomationCost(protocol.AutomationBySchedule, 0.4)
	m.endAutomationTurn(protocol.AutomationBySchedule, "limit-test", "one", true)

	check := func(when string, s protocol.AutomationSpend) {
		t.Helper()
		if !near(s.SpentUSD, 1.1) || !near(s.By[protocol.AutomationByBot], 0.7) || s.Turns != 2 || len(s.Unpriced) != 1 || s.UnpricedTurns() != 2 || s.StoppedUntil == nil {
			t.Errorf("%s: %+v", when, s)
		}
	}
	check("once it can be read", m.AutomationSpend())
	check("after a restart", start().AutomationSpend())
}

// A record with a field of another type, as after a downgrade, still counts with the rest of it.
func TestSpendingWithAFieldThatDoesNotParse(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	if err := b.store.SaveAutomationDay("2026-12-28", map[string]any{"turns": "many", "by": map[string]float64{protocol.AutomationByBot: 1.5}}); err != nil {
		t.Fatal(err)
	}
	b.noteAutomationCost(protocol.AutomationByBot, 0.1)
	b.endAutomationTurn(protocol.AutomationByBot, "limit-test", "", false)
	if s := b.AutomationSpend(); !near(s.SpentUSD, 1.6) || s.StoppedUntil == nil {
		t.Errorf("got %+v", s)
	}
	var stored automationDay
	if err := b.store.AutomationDay("2026-12-28", &stored); err != nil || !near(stored.spent(), 1.6) {
		t.Errorf("stored %+v, %v", stored, err)
	}
}
