//go:build !js

package sessioncmd

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUsageHistoryTable(t *testing.T) {
	days := protocol.UsageHistoryDays(time.Date(2026, 3, 2, 15, 0, 0, 0, time.Local), 3)
	history := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{
		{Start: days[0], Provider: "codex", Project: "app", Turns: 2, InputTokens: 100, CachedInputTokens: 900, OutputTokens: 10},
		{Start: days[2], Provider: "claude", Model: "opus", Turns: 1, InputTokens: 400, OutputTokens: 40, CostUSD: 1.5},
		{Start: days[2], Provider: "codex", Project: "app", Turns: 1, InputTokens: 50, OutputTokens: 5},
	}}
	for by, want := range map[string]string{
		"day":      "2026-02-28 2026-03-02",
		"month":    "2026-02 2026-03",
		"provider": "codex claude",
		"model":    "codex/default claude/opus",
		"project":  "app -",
	} {
		var keys []string
		for _, g := range history.Totals(usageHistoryKeys[by]) {
			keys = append(keys, g.Key)
		}
		if got := strings.Join(keys, " "); got != want {
			t.Errorf("by %s: %q, want %q", by, got, want)
		}
	}
	totals := history.Totals(usageHistoryKeys["provider"])
	protocol.SortUsageTotals(totals)
	var out strings.Builder
	writeUsageHistory(&out, totals, "provider", &days[0])
	want := `  PROVIDER  TURNS  INPUT  CACHED  OUTPUT   COST
    claude      1    400       0      40  $1.50
     codex      3    150     900      15      -
     total      4    550     900      55  $1.50
Recorded since 2026-02-28.
`
	if out.String() != want {
		t.Errorf("table:\n%s\nwant:\n%s", out.String(), want)
	}

	history.Rows[1].CostUnknown = true
	history.Rows = append(history.Rows, protocol.UsageHistoryRow{Start: days[2], Provider: "kaji", Model: "own", Turns: 1, InputTokens: 7, CostUnknown: true})
	totals = history.Totals(usageHistoryKeys["provider"])
	out.Reset()
	writeUsageHistory(&out, totals, "provider", &days[0])
	want = `  PROVIDER  TURNS  INPUT  CACHED  OUTPUT     COST
     codex      3    150     900      15        -
    claude      1    400       0      40   $1.50+
      kaji      1      7       0       0  unknown
     total      5    557     900      55   $1.50+
Recorded since 2026-02-28.
A cost with + or unknown leaves out turns whose cost is not known.
`
	if out.String() != want {
		t.Errorf("table:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestUsageHistoryFilterSortAndNewGroupings(t *testing.T) {
	hour := time.Date(2026, 3, 2, 15, 0, 0, 0, time.Local)
	history := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{
		{Start: hour, Provider: "codex", Model: "gpt-5", Project: "app", Workdir: "/work/app/wt-a", ServerID: "srv-1", ServerName: "build", Turns: 3, InputTokens: 900, OutputTokens: 100, CostUSD: 0.25},
		{Start: hour.Add(time.Hour), Provider: "claude", Model: "opus", Project: "app", Workdir: "/work/app/wt-b", ServerID: "srv-2", ServerName: "studio", Turns: 1, InputTokens: 200, OutputTokens: 50, CostUSD: 2.00},
	}}
	for by, want := range map[string]string{
		"hour":    "2026-03-02 15:00 2026-03-02 16:00",
		"workdir": "/work/app/wt-a /work/app/wt-b",
		"server":  "build studio",
	} {
		var keys []string
		for _, g := range history.Totals(usageHistoryKeys[by]) {
			keys = append(keys, g.Key)
		}
		if got := strings.Join(keys, " "); got != want {
			t.Errorf("by %s: %q, want %q", by, got, want)
		}
	}
	filtered := history.Filter(protocol.UsageHistoryFilter{Workdir: "/work/app/wt-b"})
	if len(filtered.Rows) != 1 || filtered.Rows[0].Provider != "claude" {
		t.Fatalf("filtered = %+v", filtered.Rows)
	}
	totals := history.Totals(usageHistoryKeys["provider"])
	protocol.SortUsageTotalsByCost(totals)
	if len(totals) != 2 || totals[0].Key != "claude" || totals[1].Key != "codex" {
		t.Fatalf("cost-sorted totals = %+v", totals)
	}
}

func TestUsageHistoryTakesOnePeriod(t *testing.T) {
	for _, args := range [][]string{{"--all", "--to", "2026-12-01"}, {"--hours", "3", "--to", "2026-12-01"}, {"--days", "3", "--to", "2026-12-01"}, {"--days", "3", "--from", "2026-12-01"}} {
		cmd := newUsageHistoryCmd()
		if err := cmd.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		if err := cmd.ValidateFlagGroups(); err == nil {
			t.Errorf("%v: one of the two periods is ignored without a word", args)
		}
	}
}
