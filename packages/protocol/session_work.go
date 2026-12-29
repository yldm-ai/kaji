package protocol

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// WorkSummary is what finished work took, as it was measured and as the provider reported it. Nothing in it is estimated: what nobody told is left out and marked as unknown.
type WorkSummary struct {
	// DurationMs is the time from start to end, with that of the tools and of waiting for the user.
	DurationMs int64 `json:"durationMs,omitempty"`
	// ToolCalls counts the session's own tool calls, not those of its subagents.
	ToolCalls int `json:"toolCalls,omitempty"`
	// InputTokens leaves out what the model read from its cache, as SessionUsage does.
	InputTokens       int64 `json:"inputTokens,omitempty"`
	CachedInputTokens int64 `json:"cachedInputTokens,omitempty"`
	OutputTokens      int64 `json:"outputTokens,omitempty"`
	// TokensUnknown says that the tokens leave out some of the work, as the provider did not report them.
	TokensUnknown bool    `json:"tokensUnknown,omitempty"`
	CostUSD       float64 `json:"costUsd,omitempty"`
	// CostUnknown says that CostUSD leaves out some of the work, as nobody knows what it cost.
	CostUnknown bool `json:"costUnknown,omitempty"`
}

// SessionWork sums up the finished turns of a session.
type SessionWork struct {
	// Turns counts the finished turns, without compactions, which count toward Total only.
	Turns int `json:"turns,omitempty"`
	// Last is the turn that finished last; nil without one, and once that turn was rewound.
	Last *WorkSummary `json:"last,omitempty"`
	// Total is all the work of the session, with turns that were stopped, failed or rewound.
	Total WorkSummary `json:"total,omitzero"`
	// Partial says that the session had worked before its daemon began to count, which Total leaves out.
	Partial bool `json:"partial,omitempty"`
}

// Clone returns a copy of w that shares nothing with it.
func (w *SessionWork) Clone() *SessionWork {
	if w == nil {
		return nil
	}
	c := *w
	if w.Last != nil {
		last := *w.Last
		c.Last = &last
	}
	return &c
}

// Equal reports whether both say the same.
func (w *SessionWork) Equal(o *SessionWork) bool {
	if w == nil || o == nil {
		return w == o
	}
	if (w.Last == nil) != (o.Last == nil) || w.Last != nil && *w.Last != *o.Last {
		return false
	}
	return w.Turns == o.Turns && w.Total == o.Total && w.Partial == o.Partial
}

// Add counts o toward s.
func (s *WorkSummary) Add(o WorkSummary) {
	s.DurationMs += o.DurationMs
	s.ToolCalls += o.ToolCalls
	s.InputTokens += o.InputTokens
	s.CachedInputTokens += o.CachedInputTokens
	s.OutputTokens += o.OutputTokens
	s.TokensUnknown = s.TokensUnknown || o.TokensUnknown
	s.CostUSD += o.CostUSD
	s.CostUnknown = s.CostUnknown || o.CostUnknown
}

// OutputRate is how many tokens the model wrote per second of DurationMs, so tools and waiting slow it down. It is 0 when that is not known.
func (s WorkSummary) OutputRate() float64 {
	if s.TokensUnknown || s.OutputTokens <= 0 || s.DurationMs <= 0 {
		return 0
	}
	return float64(s.OutputTokens) / (float64(s.DurationMs) / 1000)
}

// FormatRate writes a rate with one decimal below ten.
func FormatRate(rate float64) string {
	if rate < 9.95 {
		return strconv.FormatFloat(rate, 'f', 1, 64)
	}
	return strconv.FormatFloat(math.Round(rate), 'f', 0, 64)
}

// TurnWork is what the turn that item ends took, as far as the item says.
func (item TimelineItem) TurnWork() WorkSummary {
	s := WorkSummary{DurationMs: item.TurnDurationMs, ToolCalls: item.TurnToolCalls}
	u := item.TurnUsage
	if u == nil {
		s.TokensUnknown, s.CostUnknown = true, true
		return s
	}
	s.InputTokens, s.CachedInputTokens, s.OutputTokens = int64(u.InputTokens), int64(u.CachedInputTokens), int64(u.OutputTokens)
	s.TokensUnknown = s.InputTokens+s.CachedInputTokens+s.OutputTokens == 0
	s.CostUSD, s.CostUnknown = u.TotalCostUSD, u.CostUnknown
	return s
}

// Plain is s in one line of English: "12m 5s, 34 tools, 45.0k in / 7.9k out, $0.42, 11 tok/s". A plus sign marks a number that leaves something out.
func (s WorkSummary) Plain() string {
	parts := make([]string, 0, 5)
	parts = append(parts, max(time.Duration(s.DurationMs)*time.Millisecond, time.Second).Round(time.Second).String())
	if s.ToolCalls == 1 {
		parts = append(parts, "1 tool")
	} else {
		parts = append(parts, strconv.Itoa(s.ToolCalls)+" tools")
	}
	plus := func(unknown bool) string {
		if unknown {
			return "+"
		}
		return ""
	}
	if s.InputTokens+s.CachedInputTokens+s.OutputTokens == 0 {
		parts = append(parts, "tokens unknown")
	} else {
		more := plus(s.TokensUnknown)
		parts = append(parts, compactCount(s.InputTokens)+more+" in / "+compactCount(s.OutputTokens)+more+" out")
	}
	switch {
	case s.CostUSD > 0 && s.CostUSD < 0.01:
		parts = append(parts, fmt.Sprintf("$%.4f", s.CostUSD)+plus(s.CostUnknown))
	case s.CostUSD > 0 || !s.CostUnknown:
		parts = append(parts, fmt.Sprintf("$%.2f", s.CostUSD)+plus(s.CostUnknown))
	default:
		parts = append(parts, "cost unknown")
	}
	if r := s.OutputRate(); r > 0 {
		parts = append(parts, FormatRate(r)+" tok/s")
	}
	return strings.Join(parts, ", ")
}

// Plain is the whole work of the session in one line, "" before its first turn finished.
func (w *SessionWork) Plain() string {
	switch {
	case w == nil || w.Total == (WorkSummary{}):
		return ""
	case w.Partial:
		return "at least " + w.Total.Plain()
	}
	return w.Total.Plain()
}

func compactCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	case n >= 1_000:
		return strconv.FormatFloat(float64(n)/1_000, 'f', 1, 64) + "k"
	}
	return strconv.FormatInt(n, 10)
}
