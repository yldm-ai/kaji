package usageview

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHistoryBars(t *testing.T) {
	days := protocol.UsageHistoryDays(time.Now(), 3)
	bars := historyBars(&state.UsageHistoryView{Starts: days, History: protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{
		// The daemon answers in its own time zone.
		{Start: days[0].UTC(), Provider: "codex", Turns: 1, InputTokens: 40, OutputTokens: 10},
		{Start: days[2].UTC(), Provider: "codex", Turns: 1, InputTokens: 90, CachedInputTokens: 5000},
		{Start: days[2].UTC(), Provider: "claude", Turns: 2, InputTokens: 100, OutputTokens: 10, CostUnknown: true},
	}}})
	if len(bars) != 3 || bars[0].Share != .25 || bars[1].Turns != 0 || bars[1].Share != 0 || bars[2].Share != 1 || bars[2].Tokens() != 200 || bars[2].Turns != 3 || bars[0].CostUnknown || !bars[2].CostUnknown {
		t.Fatalf("bars = %+v", bars)
	}
	for i, d := range days {
		if got, want := bars[i].dateKey, d.Format(time.DateOnly); got != want {
			t.Fatalf("bar[%d].dateKey = %q, want %q", i, got, want)
		}
	}
}

func TestHistoryCalendar(t *testing.T) {
	// 28 December 2026 is a Monday.
	days := protocol.UsageHistoryDays(time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC), historyYear)
	view := &state.UsageHistoryView{Starts: days, History: protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{
		{Start: days[0], Turns: 1, InputTokens: 10},
		{Start: days[364], Turns: 1, InputTokens: 100},
	}}}
	if !isHistoryYear(view) || isHistoryYear(&state.UsageHistoryView{Starts: days[:90]}) || isHistoryYear(nil) {
		t.Fatal("only a year shows as a calendar")
	}
	for firstDay, want := range map[int]struct{ weeks, firstRow, lastRow int }{0: {53, 1, 1}, 1: {53, 0, 0}, 7: {53, 1, 1}} {
		weeks := historyWeeks(historyBars(view), firstDay)
		if len(weeks) != want.weeks || weeks[0][want.firstRow].dateKey != "2025-12-29" || weeks[len(weeks)-1][want.lastRow].dateKey != "2026-12-28" {
			t.Fatalf("weeks from day %d: %d, first %+v, last %+v", firstDay, len(weeks), weeks[0], weeks[len(weeks)-1])
		}
		held, columns := 0, 0
		for _, w := range weeks {
			for _, b := range w {
				if b.dateKey != "" {
					held++
				}
			}
		}
		for _, m := range historyMonths(weeks) {
			columns += m.Weeks
		}
		if held != len(days) || columns != len(weeks) {
			t.Fatalf("weeks from day %d hold %d days, their months %d columns", firstDay, held, columns)
		}
	}
	bars := historyBars(view)
	if a, b, c := historyLevel(bars[0]), historyLevel(bars[1]), historyLevel(bars[364]); a != 1 || b != 0 || c != 4 {
		t.Fatalf("levels = %d, %d, %d", a, b, c)
	}
}

func TestHistoryTotalsMatchesProtocol(t *testing.T) {
	v := buildBenchHistoryView(30)
	v.History.Rows[4].CostUnknown = true
	for _, tc := range []struct {
		by  string
		key func(protocol.UsageHistoryRow) string
	}{
		{state.UsageByModel, historyModelKey},
		{state.UsageByProject, historyProjectKey},
	} {
		got := historyTotals(v, tc.by)
		want := v.History.Totals(tc.key)
		protocol.SortUsageTotals(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("historyTotals(%q) = %+v, want %+v", tc.by, got, want)
		}
	}
}

func TestCompactTokens(t *testing.T) {
	for n, want := range map[int64]string{
		-5: "-5", 0: "0", 940: "940", 999: "999", 1000: "1.0k",
		12_449: "12.4k", 99_950: "100k", 99_960: "100k", 999_400: "999k",
		999_499: "999k", 999_500: "1.0M", 999_600: "1.0M",
		3_140_000: "3.1M", 999_499_999: "999M", 999_500_000: "1.0B",
		2_000_000_000: "2.0B",
	} {
		if got := CompactTokens(n); got != want {
			t.Errorf("%d = %q, want %q", n, got, want)
		}
	}
}

func TestSpend(t *testing.T) {
	for usd, want := range map[float64]string{0: "–", .0001: "<$0.01", .005: "$0.01", .02: "$0.02", 12.345: "$12.35", 1234.5: "$1234.50"} {
		if got := Spend(usd); got != want {
			t.Errorf("%v = %q, want %q", usd, got, want)
		}
	}
}
