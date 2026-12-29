package protocol

import "testing"

func TestWorkSummaryPlain(t *testing.T) {
	full := WorkSummary{DurationMs: 725_000, ToolCalls: 34, InputTokens: 45_000, CachedInputTokens: 900_000, OutputTokens: 7_900, CostUSD: 0.42}
	for _, c := range []struct {
		work *SessionWork
		want string
	}{
		{nil, ""},
		{&SessionWork{}, ""},
		{&SessionWork{Total: full}, "12m5s, 34 tools, 45.0k in / 7.9k out, $0.42, 11 tok/s"},
		{&SessionWork{Total: full, Partial: true}, "at least 12m5s, 34 tools, 45.0k in / 7.9k out, $0.42, 11 tok/s"},
		// What was not reported is never a number: no speed from part of the tokens, and no cost of zero.
		{&SessionWork{Total: WorkSummary{DurationMs: 3000, ToolCalls: 1, TokensUnknown: true, CostUnknown: true}}, "3s, 1 tool, tokens unknown, cost unknown"},
		{&SessionWork{Total: WorkSummary{DurationMs: 3000, InputTokens: 10, OutputTokens: 90, TokensUnknown: true, CostUSD: 0.002, CostUnknown: true}}, "3s, 0 tools, 10+ in / 90+ out, $0.0020+"},
		{&SessionWork{Total: WorkSummary{DurationMs: 20_000, InputTokens: 10, OutputTokens: 90}}, "20s, 0 tools, 10 in / 90 out, $0.00, 4.5 tok/s"},
	} {
		if got := c.work.Plain(); got != c.want {
			t.Errorf("Plain() = %q, want %q", got, c.want)
		}
	}
}
