//go:build !js

package providers

import (
	"encoding/json"
	"strings"
	"unsafe"

	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// tokensSince is what was used between two readings of a running total, base first. A total below its base was started over, and all of it is new. Cost and context stay those of total.
func tokensSince(base, total protocol.SessionUsage) protocol.SessionUsage {
	if total.InputTokens < base.InputTokens || total.CachedInputTokens < base.CachedInputTokens || total.OutputTokens < base.OutputTokens {
		return total
	}
	total.InputTokens -= base.InputTokens
	total.CachedInputTokens -= base.CachedInputTokens
	total.OutputTokens -= base.OutputTokens
	return total
}

// codexTokenCount is one breakdown of a thread/tokenUsage/updated notification, whose input counts include the cached ones.
type codexTokenCount struct {
	Input  int `json:"inputTokens"`
	Cached int `json:"cachedInputTokens"`
	Output int `json:"outputTokens"`
	Total  int `json:"totalTokens"`
}

func (c codexTokenCount) usage() protocol.SessionUsage {
	return protocol.SessionUsage{InputTokens: max(0, c.Input-c.Cached), CachedInputTokens: c.Cached, OutputTokens: c.Output}
}

// codexTurnTokens adds up a turn's requests over its thread and the threads of its sub-agents. Codex repeats a notification when only its rate limits changed, so it takes the difference of the running totals and never sums the last requests.
type codexTurnTokens struct {
	// Single-thread fast path avoids allocating maps when no sub-agent threads report usage.
	ownID     string
	ownBase   protocol.SessionUsage
	ownNow    protocol.SessionUsage
	hasOwn    bool
	base, now map[string]protocol.SessionUsage
	max, used int
}

func parseCodexTokenCount(v gjson.Result) codexTokenCount {
	var tc codexTokenCount
	if !v.IsObject() {
		return tc
	}
	v.ForEach(func(k, fv gjson.Result) bool {
		if fv.Type != gjson.Number {
			return true
		}
		switch k.Str {
		case "inputTokens":
			tc.Input = int(fv.Int())
		case "cachedInputTokens":
			tc.Cached = int(fv.Int())
		case "outputTokens":
			tc.Output = int(fv.Int())
		case "totalTokens":
			tc.Total = int(fv.Int())
		}
		return true
	})
	return tc
}

// observe takes in a notification and returns the turn's usage so far. threadID and turnID name the running turn; a resumed thread first repeats the totals of its previous turn, under that turn's id.
func (c *codexTurnTokens) observe(raw json.RawMessage, threadID, turnID string) (protocol.SessionUsage, bool) {
	p := gjson.Parse(unsafe.String(unsafe.SliceData(raw), len(raw)))
	if !p.IsObject() {
		return protocol.SessionUsage{}, false
	}
	var (
		nThreadID     string
		nTurnID       string
		lastCount     codexTokenCount
		totalCount    codexTokenCount
		hasTotal      bool
		contextWindow int
	)
	p.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "threadId":
			if v.Type == gjson.String {
				nThreadID = v.Str
			}
		case "turnId":
			if v.Type == gjson.String {
				nTurnID = v.Str
			}
		case "tokenUsage":
			if v.IsObject() {
				v.ForEach(func(uk, uv gjson.Result) bool {
					switch uk.Str {
					case "last":
						lastCount = parseCodexTokenCount(uv)
					case "total":
						if uv.IsObject() {
							totalCount = parseCodexTokenCount(uv)
							hasTotal = true
						}
					case "modelContextWindow":
						if uv.Type == gjson.Number {
							contextWindow = int(uv.Int())
						}
					}
					return true
				})
			}
		}
		return true
	})
	last := lastCount.usage()
	total := last
	if hasTotal {
		total = totalCount.usage()
	}
	own := nThreadID == "" || nThreadID == threadID
	if own && contextWindow > 0 {
		// The last request's total is what the thread holds in the model's context window.
		c.max, c.used = contextWindow, lastCount.Total
	}
	// Fast single-thread path when no sub-agent map has been allocated yet.
	if c.base == nil && (!c.hasOwn || nThreadID == c.ownID) {
		switch {
		case own && nTurnID != "" && nTurnID != turnID:
			c.ownBase = total
		case !c.hasOwn:
			c.ownBase = tokensSince(last, total)
		}
		if !c.hasOwn {
			c.ownID = strings.Clone(nThreadID)
		}
		c.ownNow = total
		c.hasOwn = true
		d := tokensSince(c.ownBase, c.ownNow)
		u := protocol.SessionUsage{
			InputTokens:            d.InputTokens,
			CachedInputTokens:      d.CachedInputTokens,
			OutputTokens:           d.OutputTokens,
			ContextWindowMaxTokens: c.max,
			ContextWindowUsed:      c.used,
		}
		return u, u != protocol.SessionUsage{}
	}
	if c.base == nil {
		c.base = make(map[string]protocol.SessionUsage, 4)
		c.now = make(map[string]protocol.SessionUsage, 4)
		if c.hasOwn {
			c.base[c.ownID] = c.ownBase
			c.now[c.ownID] = c.ownNow
		}
	}
	if _, seen := c.base[nThreadID]; seen {
		if own && nTurnID != "" && nTurnID != turnID {
			c.base[nThreadID] = total
		}
		c.now[nThreadID] = total
	} else {
		tid := strings.Clone(nThreadID)
		if own && nTurnID != "" && nTurnID != turnID {
			c.base[tid] = total
		} else {
			c.base[tid] = tokensSince(last, total)
		}
		c.now[tid] = total
	}
	u := protocol.SessionUsage{ContextWindowMaxTokens: c.max, ContextWindowUsed: c.used}
	for id, now := range c.now {
		d := tokensSince(c.base[id], now)
		u.InputTokens += d.InputTokens
		u.CachedInputTokens += d.CachedInputTokens
		u.OutputTokens += d.OutputTokens
	}
	return u, u != protocol.SessionUsage{}
}

// claudeResultUsage reads the token counts of a result event, which cover the requests of its turn. Claude names the tokens it wrote to the cache apart from the rest of the fresh input.
func claudeResultUsage(ev map[string]any, u *protocol.SessionUsage) {
	usage, _ := ev["usage"].(map[string]any)
	count := func(key string) int {
		v, _ := usage[key].(float64)
		return int(v)
	}
	u.InputTokens = count("input_tokens") + count("cache_creation_input_tokens")
	u.CachedInputTokens = count("cache_read_input_tokens")
	u.OutputTokens = count("output_tokens")
}
