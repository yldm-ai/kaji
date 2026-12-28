//go:build !js

package screens

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAutomationsSayWhatTheyCostToday follows a day: nothing, then money, then a turn whose cost nobody knows, then the used-up budget.
func TestAutomationsSayWhatTheyCostToday(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgScheduleListReq, []protocol.Schedule{{ID: "night", Name: "Nightly check", Prompt: "Read the logs", Cron: "0 2 * * *"}})
		h.Always(protocol.MsgScheduleRuntimeReq, protocol.ScheduleRuntimeSnapshot{})
	}, func(cx *core.Scope, s *state.AppState) core.Node { return AutomationsScreen(cx, s) }, nsgotest.Size(1000, 520))
	show := func(s protocol.AutomationSpend) {
		r.Post(func() { r.State.ScheduleRuntime.Set(protocol.ScheduleRuntimeSnapshot{Spend: &s}) })
		r.Settle()
	}
	show(protocol.AutomationSpend{Day: "2026-12-28"})
	if r.Exists("id:automation-spend") {
		t.Error("a day without automations and without a budget has a line")
	}
	show(protocol.AutomationSpend{Day: "2026-12-28", SpentUSD: 0.426, Turns: 2})
	if got := r.Find("id:automation-spend-today").Text; got != "$0.43 spent today" {
		t.Errorf("without a budget it says %q", got)
	}
	if r.Exists("id:automation-spend-unknown") {
		t.Error("it names unknown costs that are not there")
	}
	unknown := []protocol.UnpricedTurns{{Provider: "codex", Model: "gpt-5", Turns: 2}, {Provider: "codex", Model: "own", Turns: 1}, {Provider: "gemini", Turns: 1}}
	show(protocol.AutomationSpend{Day: "2026-12-28", SpentUSD: 3.5, Turns: 9, LimitUSD: 10, Unpriced: unknown})
	if got := r.Find("id:automation-spend-today").Text; got != "$3.50 of $10.00 spent today" {
		t.Errorf("with a budget it says %q", got)
	}
	if got := r.Find("id:automation-spend-unknown").Text; got != "4 turns without a known cost: Codex, gemini" {
		t.Errorf("the unknown costs read %q", got)
	}
	r.Screenshot("day-budget/spent")
	until := time.Date(2026, 12, 29, 0, 0, 0, 0, time.Local)
	show(protocol.AutomationSpend{Day: "2026-12-28", SpentUSD: 10.18, Turns: 12, LimitUSD: 10, Unpriced: unknown, StoppedUntil: &until})
	if got := r.Find("id:automation-spend-today").Text; got != "The budget of the day is used up: $10.18 of $10.00. Automations go on at 00:00." {
		t.Errorf("used up, it says %q", got)
	}
	r.Screenshot("day-budget/used-up")
	r.Press("id:automation-spend-settings")
	if got := r.State.SettingsSection.GetUntracked(); got != state.SettingsModels {
		t.Errorf("the button opens %q", got)
	}
}

// TestBoardSaysThatItWaitsForTheNextDay shows auto-run while the budget of the day is used up.
func TestBoardSaysThatItWaitsForTheNextDay(t *testing.T) {
	until := time.Date(2026, 12, 29, 0, 0, 0, 0, time.Local)
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBoardListReq, protocol.BoardListResponse{Boards: []protocol.Board{{ID: "b1", ProjectID: "kaji", Name: "Board", AutoRun: protocol.BoardAutoRun{Enabled: true, Concurrency: 2, BudgetUntil: &until}}}})
		h.Always(protocol.MsgBoardCardListReq, protocol.BoardCardListResponse{Cards: []protocol.BoardCard{{ID: "c1", BoardID: "b1", Title: "Tidy the log", Status: protocol.BoardTodo}}})
	}, func(cx *core.Scope, s *state.AppState) core.Node { return FleetBoardHeader(cx, s) }, nsgotest.Size(1000, 160))
	r.Post(func() { r.State.Boards.Load("kaji") })
	r.WaitFor("id:board-budget", 5*time.Second)
	if got := r.Find("id:board-budget").Text; !strings.Contains(got, "00:00") {
		t.Errorf("the board says %q", got)
	}
	r.Screenshot("day-budget/board")
}

// TestBudgetOfTheDayIsASetting sets it beside the other limits.
func TestBudgetOfTheDayIsASetting(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node { return settingsLimits(cx, s) }, nsgotest.Size(820, 620))
	r.WaitFor("id:settings-limits-automation-day", 5*time.Second)
	r.Screenshot("day-budget/setting")
}
