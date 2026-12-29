package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnSummary(t *testing.T) {
	last := protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnModel: "gpt-5", TurnDurationMs: 90_000, TurnToolCalls: 12,
		TurnUsage: &protocol.SessionUsage{InputTokens: 45_000, OutputTokens: 1_800, TotalCostUSD: 0.42}}
	old := last
	old.TurnToolCalls, old.TurnUsage = 0, nil
	work := &protocol.SessionWork{Turns: 2, Partial: true, Total: protocol.WorkSummary{DurationMs: 180_000, ToolCalls: 1, InputTokens: 50_000, OutputTokens: 3_600, CostUSD: 1, CostUnknown: true}}
	got := map[string]string{}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		got["reply"] = turnMetrics(cx, last)
		got["nothing reported"] = turnMetrics(cx, old)
		got["still running"] = TurnSummary(cx, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage})
		got["details"] = turnMetricsDetail(cx, last, &protocol.SessionSnapshot{Work: work})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Locale: "en"}))
	for name, want := range map[string]string{
		"reply":            "gpt-5 · 1m 30s · 12 tools · 45.0k / 1.8k · $0.4200 · 20 tok/s",
		"nothing reported": "gpt-5 · 1m 30s",
		"still running":    "",
		"details": "Time: 1m 30s\nTool calls: 12\nTokens: 45,000 in, 1,800 out\nCost: $0.4200\nWritten per second, tools and waiting included: 20 tokens\n" +
			"Whole session, at least: 3m 00s · 1 tool · 50.0k / 3.6k · $1.0000 or more · 20 tok/s",
	} {
		if got[name] != want {
			t.Errorf("%s: %q, want %q", name, got[name], want)
		}
	}
}
