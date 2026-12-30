package protocol

import (
	"testing"
	"time"
)

func TestUsageHistoryDays(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	// Summer time begins on 29 March 2026, a day of 23 hours.
	days := UsageHistoryDays(time.Date(2026, 3, 30, 8, 0, 0, 0, zone), 3)
	if len(days) != 3 || days[0].Format(time.DateTime) != "2026-03-28 00:00:00" || days[2].Sub(days[1]) != 23*time.Hour {
		t.Fatalf("days = %v", days)
	}
	if err := (UsageHistoryRequest{Starts: days}).Validate(); err != nil {
		t.Fatal(err)
	}
	for name, starts := range map[string][]time.Time{"none": nil, "out of order": {days[1], days[0]}, "twice": {days[0], days[0]}, "too many": UsageHistoryDays(days[0], MaxUsageHistoryPeriods+1)} {
		if (UsageHistoryRequest{Starts: starts}).Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	months := UsageHistoryMonths(time.Date(2026, 3, 30, 8, 0, 0, 0, zone))
	if first, last := months[0].Format(time.DateTime), months[len(months)-1].Format(time.DateTime); first != "2016-04-01 00:00:00" || last != "2026-03-01 00:00:00" {
		t.Fatalf("months from %s to %s", first, last)
	}
	if err := (UsageHistoryRequest{Starts: months}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestUsageHistoryHoursAndRange(t *testing.T) {
	now := time.Date(2026, 12, 30, 14, 37, 22, 0, time.UTC)
	hours := UsageHistoryHours(now, 24)
	if len(hours) != 24 {
		t.Fatalf("len(hours) = %d, want 24", len(hours))
	}
	if got, want := hours[0].Format(time.RFC3339), "2026-12-29T15:00:00Z"; got != want {
		t.Fatalf("hours[0] = %s, want %s", got, want)
	}
	if got, want := hours[23].Format(time.RFC3339), "2026-12-30T14:00:00Z"; got != want {
		t.Fatalf("hours[23] = %s, want %s", got, want)
	}
	if err := (UsageHistoryRequest{Starts: hours}).Validate(); err != nil {
		t.Fatal(err)
	}

	from := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)
	rng, err := UsageHistoryRange(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(rng) != 4 || rng[0].Format(time.DateOnly) != "2026-12-25" || rng[3].Format(time.DateOnly) != "2026-12-28" {
		t.Fatalf("range = %v", rng)
	}
	if err := (UsageHistoryRequest{Starts: rng}).Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := UsageHistoryRange(to, from); err == nil {
		t.Fatal("reversed range should fail")
	}
	if _, err := UsageHistoryRange(from, from.AddDate(0, 0, MaxUsageHistoryPeriods+5)); err == nil {
		t.Fatal("over-limit range should fail")
	}
}

func TestUsageHistoryFilterAndCostSort(t *testing.T) {
	day := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	h := UsageHistory{
		Since: &day,
		Rows: []UsageHistoryRow{
			{Start: day, Provider: "claude", Model: "sonnet", Project: "kaji", Workdir: "/work/kaji", ServerID: "srv-a", ServerName: "Build A", Turns: 2, InputTokens: 100, OutputTokens: 20, CostUSD: 2.5},
			{Start: day, Provider: "codex", Model: "gpt-5", Project: "kaji", Workdir: "/work/kaji/wt1", ServerID: "srv-b", ServerName: "Studio", Turns: 5, InputTokens: 1000, OutputTokens: 500, CostUSD: 0.4},
			{Start: day, Provider: "claude", Model: "opus", Project: "docs", Workdir: "/work/docs", ServerID: "srv-a", ServerName: "Build A", Turns: 1, InputTokens: 50, OutputTokens: 10, CostUSD: 1.0},
		},
	}

	if got := h.Filter(UsageHistoryFilter{}); len(got.Rows) != 3 {
		t.Fatalf("empty filter len = %d, want 3", len(got.Rows))
	}
	if got := h.Filter(UsageHistoryFilter{Provider: "CLAUDE", Workdir: "/work/kaji"}); len(got.Rows) != 1 || got.Rows[0].Model != "sonnet" {
		t.Fatalf("provider+workdir filter = %+v", got.Rows)
	}
	if got := h.Filter(UsageHistoryFilter{Model: "claude\x00opus"}); len(got.Rows) != 1 || got.Rows[0].Model != "opus" {
		t.Fatalf("null-delimited model filter = %+v", got.Rows)
	}
	if got := h.Filter(UsageHistoryFilter{Model: "codex/gpt-5"}); len(got.Rows) != 1 || got.Rows[0].Model != "gpt-5" {
		t.Fatalf("slash-delimited model filter = %+v", got.Rows)
	}
	if got := h.Filter(UsageHistoryFilter{Server: "studio"}); len(got.Rows) != 1 || got.Rows[0].ServerID != "srv-b" {
		t.Fatalf("server name filter = %+v", got.Rows)
	}
	if got := h.Filter(UsageHistoryFilter{Server: "srv-a", Project: "docs"}); len(got.Rows) != 1 || got.Rows[0].Workdir != "/work/docs" {
		t.Fatalf("server id + project filter = %+v", got.Rows)
	}

	totals := h.Totals(func(r UsageHistoryRow) string { return r.Provider + "/" + r.Model })
	SortUsageTotalsByCost(totals)
	if len(totals) != 3 || totals[0].Key != "claude/sonnet" || totals[1].Key != "claude/opus" || totals[2].Key != "codex/gpt-5" {
		t.Fatalf("SortUsageTotalsByCost = %+v", totals)
	}
}
