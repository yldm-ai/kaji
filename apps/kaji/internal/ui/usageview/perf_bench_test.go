package usageview

import (
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFormatPercentAndMetricValue(t *testing.T) {
	negZero := math.Copysign(0, -1)
	pctCases := []struct {
		in   float64
		want string
	}{
		{0, "0%"},
		{negZero, "-0%"},
		{25, "25%"},
		{42.5, "42.5%"},
		{100, "100%"},
		{125, "125%"},
		{-5, "-5%"},
	}
	for _, tc := range pctCases {
		if got := FormatPercent(tc.in); got != tc.want {
			t.Errorf("FormatPercent(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	metricCases := []struct {
		in   protocol.UsageMetric
		want string
	}{
		{protocol.UsageMetric{Label: "5h", UsedPercent: 64.5}, "5h: 64.5%"},
		{protocol.UsageMetric{Label: "5h", UsedPercent: 50}, "5h: 50%"},
		{protocol.UsageMetric{Label: "Spend", Used: 12.3456, Unit: "usd"}, "Spend: $12.3456"},
		{protocol.UsageMetric{Label: "Tokens", Used: 150000, Unit: "tok"}, "Tokens: 150000 tok"},
		{protocol.UsageMetric{Label: "Requests", Used: 12.5, Unit: "req"}, "Requests: 12.50 req"},
	}
	for _, tc := range metricCases {
		if got := FormatMetricValue(tc.in); got != tc.want {
			t.Errorf("FormatMetricValue(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func BenchmarkFormatPercent(b *testing.B) {
	vals := []float64{0, 25, 42.5, 78.3, 100}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, v := range vals {
			sink = FormatPercent(v)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkFormatMetricValue(b *testing.B) {
	metrics := []protocol.UsageMetric{
		{Label: "5h", UsedPercent: 64.5},
		{Label: "Spend", Used: 12.3456, Unit: "usd"},
		{Label: "Tokens", Used: 150000, Unit: "tok"},
		{Label: "Requests", Used: 12.5, Unit: "req"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, m := range metrics {
			sink = FormatMetricValue(m)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func TestGroupPinned(t *testing.T) {
	if got := groupPinned(nil); got != nil {
		t.Fatalf("groupPinned(nil) = %v, want nil", got)
	}
	windows := []state.PinnedUsageWindow{
		{Provider: "claude", ProviderLabel: "Claude", Key: "claude:5h"},
		{Provider: "claude", ProviderLabel: "Claude", Key: "claude:7d"},
		{Provider: "codex", ProviderLabel: "Codex", Key: "codex:5h"},
		{Provider: "gemini", ProviderLabel: "Gemini", Key: "gemini:day"},
		{Provider: "gemini", ProviderLabel: "Gemini", Key: "gemini:week"},
	}
	groups := groupPinned(windows)
	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}
	if groups[0].provider != "claude" || len(groups[0].windows) != 2 || groups[0].windows[1].Key != "claude:7d" {
		t.Fatalf("unexpected group 0: %+v", groups[0])
	}
	if groups[1].provider != "codex" || len(groups[1].windows) != 1 || groups[1].windows[0].Key != "codex:5h" {
		t.Fatalf("unexpected group 1: %+v", groups[1])
	}
	if groups[2].provider != "gemini" || len(groups[2].windows) != 2 || groups[2].windows[1].Key != "gemini:week" {
		t.Fatalf("unexpected group 2: %+v", groups[2])
	}
}

func BenchmarkGroupPinned(b *testing.B) {
	windows := []state.PinnedUsageWindow{
		{Provider: "claude", ProviderLabel: "Claude", Key: "claude:5h"},
		{Provider: "claude", ProviderLabel: "Claude", Key: "claude:7d"},
		{Provider: "codex", ProviderLabel: "Codex", Key: "codex:5h"},
		{Provider: "codex", ProviderLabel: "Codex", Key: "codex:7d"},
		{Provider: "gemini", ProviderLabel: "Gemini", Key: "gemini:day"},
		{Provider: "gemini", ProviderLabel: "Gemini", Key: "gemini:week"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []pinnedGroup
	for range b.N {
		sink = groupPinned(windows)
	}
	if len(sink) != 3 {
		b.Fatalf("len = %d, want 3", len(sink))
	}
}

func buildBenchHistoryView(days int) *state.UsageHistoryView {
	starts := protocol.UsageHistoryDays(time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local), days)
	providers := []string{"claude", "codex", "gemini", "opencode"}
	models := []string{"claude-opus-4-6", "claude-sonnet-4-6", "gpt-5.3", "gemini-2.5-pro", "o3"}
	projects := []string{"kaji", "nsgo", "nsgo-game", "sugi", "docs", "infra"}
	rows := make([]protocol.UsageHistoryRow, 0, days*16)
	for d, start := range starts {
		utc := start.UTC()
		for j := range 16 {
			p := providers[(d+j)%len(providers)]
			m := models[(d+j)%len(models)]
			proj := projects[(d+j)%len(projects)]
			rows = append(rows, protocol.UsageHistoryRow{
				Start:             utc,
				Provider:          p,
				Model:             m,
				ProjectID:         "proj-" + strconv.Itoa((d+j)%len(projects)),
				Project:           proj,
				Turns:             (j % 5) + 1,
				InputTokens:       int64(15000 + j*3200),
				CachedInputTokens: int64(45000 + j*8000),
				OutputTokens:      int64(2500 + j*700),
				CostUSD:           0.12 * float64(j+1),
			})
		}
	}
	return &state.UsageHistoryView{
		Starts:  starts,
		History: protocol.UsageHistory{Rows: rows},
	}
}

var benchHistory90 = buildBenchHistoryView(90)

func BenchmarkHistoryBars90Days(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	var sink []historyBar
	for range b.N {
		sink = historyBars(benchHistory90)
	}
	if len(sink) != 90 {
		b.Fatalf("len = %d, want 90", len(sink))
	}
}

func BenchmarkHistoryTableTotals90DaysModel(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	var sink []protocol.UsageTotal
	for range b.N {
		sink = historyTotals(benchHistory90, state.UsageByModel)
	}
	if len(sink) == 0 {
		b.Fatal("empty totals")
	}
}

func BenchmarkHistoryTableTotals90DaysProject(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	var sink []protocol.UsageTotal
	for range b.N {
		sink = historyTotals(benchHistory90, state.UsageByProject)
	}
	if len(sink) == 0 {
		b.Fatal("empty totals")
	}
}

func BenchmarkCompactTokens(b *testing.B) {
	vals := []int64{0, 42, 940, 1000, 12_449, 99_960, 999_600, 3_140_000, 2_500_000_000}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, v := range vals {
			sink = CompactTokens(v)
		}
	}
	if sink == "" {
		b.Fatal("empty")
	}
}

func BenchmarkHistorySpend(b *testing.B) {
	vals := []float64{0, 0.05, 1.25, 42.99, 1234.56}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, v := range vals {
			sink = Spend(v)
		}
	}
	if sink == "" {
		b.Fatal("empty")
	}
}

func BenchmarkResetLabel(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{})
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	b.Run("utc_future", func(b *testing.B) {
		b.ReportAllocs()
		var sink string
		for b.Loop() {
			sink = ResetLabel(cx, "2026-12-26T15:30:00Z", now)
		}
		if sink == "" {
			b.Fatal("empty")
		}
	})
	b.Run("offset_future", func(b *testing.B) {
		b.ReportAllocs()
		var sink string
		for b.Loop() {
			sink = ResetLabel(cx, "2026-12-27T00:30:00+09:00", now)
		}
		if sink == "" {
			b.Fatal("empty")
		}
	})
	b.Run("expired", func(b *testing.B) {
		b.ReportAllocs()
		var sink string
		for b.Loop() {
			sink = ResetLabel(cx, "2026-12-26T11:00:00Z", now)
		}
		if sink != "" {
			b.Fatalf("expected empty, got %q", sink)
		}
	})
}

func TestParseResetAtParity(t *testing.T) {
	samples := []string{
		"",
		"not-a-time",
		"2026-12-26T15:30:00Z",
		"2026-12-26T15:30:00.5Z",
		"2026-12-26T15:30:00.123456789Z",
		"2026-12-27T00:30:00+09:00",
		"2026-12-26T06:30:00-05:30",
		"2026-12-26T06:30:00.25-05:30",
		"2024-02-29T23:59:59Z",
		"2026-02-29T00:00:00Z",
		"2000-02-29T12:00:00Z",
		"1900-02-29T12:00:00Z",
		"2026-04-31T00:00:00Z",
		"2026-13-01T00:00:00Z",
		"2026-12-26T24:00:00Z",
		"2026-12-26T15:30:00+24:00",
		"2026-12-26T15:30:00Zextra",
		"2026-12-26T15:30:00.Z",
	}
	resetAtCache.Store(nil)
	for pass := range 2 {
		for _, s := range samples {
			want, err := time.Parse(time.RFC3339, s)
			got, ok := ParseResetAt(s)
			if ok != (err == nil) {
				t.Fatalf("pass %d: ParseResetAt(%q) ok=%v, time.Parse err=%v", pass, s, ok, err)
			}
			if ok && !got.Equal(want) {
				t.Fatalf("pass %d: ParseResetAt(%q) = %v, want %v", pass, s, got, want)
			}
		}
	}
}

func TestPass10UsageEqualParity(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	snap1 := protocol.UsageSnapshot{
		Provider: "claude", Label: "Claude", Status: "ok", FetchedAt: now,
		Metrics: []protocol.UsageMetric{{ID: "5h", Label: "5h", UsedPercent: 42}},
	}
	snap2 := snap1
	snap2.Metrics = append([]protocol.UsageMetric(nil), snap1.Metrics...)
	w1 := state.PinnedUsageWindow{Key: "claude/5h", Provider: "claude", Metric: snap1.Metrics[0], Snapshot: snap1}
	w2 := state.PinnedUsageWindow{Key: "claude/5h", Provider: "claude", Metric: snap2.Metrics[0], Snapshot: snap2}
	g1 := pinnedGroup{provider: "claude", label: "Claude", snapshot: snap1, windows: []state.PinnedUsageWindow{w1}}
	g2 := pinnedGroup{provider: "claude", label: "Claude", snapshot: snap2, windows: []state.PinnedUsageWindow{w2}}
	g3 := g2
	g3.windows = []state.PinnedUsageWindow{{Key: "claude/5h", Provider: "claude", Metric: protocol.UsageMetric{ID: "5h", UsedPercent: 55}, Snapshot: snap2}}

	if got, want := equalPinnedGroup(g1, g2), reflect.DeepEqual(g1, g2); got != want {
		t.Errorf("equalPinnedGroup(same) = %v, want %v", got, want)
	}
	if got, want := equalPinnedGroup(g1, g3), reflect.DeepEqual(g1, g3); got != want {
		t.Errorf("equalPinnedGroup(diff) = %v, want %v", got, want)
	}

	rg1 := state.ResourceGroup{Key: "ws-1", Title: "Main", Memory: 1024, Usage: []protocol.ResourceUsage{{Kind: protocol.ResourceKindSession, ID: "se-1", MemoryBytes: 1024}}}
	rg2 := rg1
	rg2.Usage = append([]protocol.ResourceUsage(nil), rg1.Usage...)
	rg3 := rg2
	rg3.Memory = 2048
	if got, want := equalResourceGroup(rg1, rg2), reflect.DeepEqual(rg1, rg2); got != want {
		t.Errorf("equalResourceGroup(same) = %v, want %v", got, want)
	}
	if got, want := equalResourceGroup(rg1, rg3), reflect.DeepEqual(rg1, rg3); got != want {
		t.Errorf("equalResourceGroup(diff) = %v, want %v", got, want)
	}
}

var benchHistory365 = buildBenchHistoryView(365)

func BenchmarkHistoryCalendar365Days(b *testing.B) {
	bars := historyBars(benchHistory365)
	b.ReportAllocs()
	b.ResetTimer()
	var ws []historyWeek
	var ms []historyMonth
	for range b.N {
		ws = historyWeeks(bars, 0)
		ms = historyMonths(ws)
	}
	if len(ws) == 0 || len(ms) == 0 {
		b.Fatal("empty calendar")
	}
}

func BenchmarkHistoryTotal90Days(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	s.Resources.History.View.Set(benchHistory90)
	total := HistoryTotal(cx, s)
	_ = total.Get()
	alt := &state.UsageHistoryView{Starts: benchHistory90.Starts, History: benchHistory90.History}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i%2 == 0 {
			s.Resources.History.View.Set(alt)
		} else {
			s.Resources.History.View.Set(benchHistory90)
		}
		if total.Get().Turns == 0 {
			b.Fatal("expected turns")
		}
	}
}
