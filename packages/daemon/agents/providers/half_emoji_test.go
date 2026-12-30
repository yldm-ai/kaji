//go:build !js

package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/msp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Half a surrogate pair costs only itself, as for encoding/json, not the character that is escaped after it.
func TestTextAfterHalfAnEmojiStays(t *testing.T) {
	for _, quoted := range []string{
		`"\ud83d\u4f60\u597d"`,
		`"\uDE00\u4f60\u597d"`,
		`"cut \ud83d\nnext line"`,
		`"\ud83d\ud83d\ude00"`,
		`"\ud83d\ude00 whole"`,
		`"a path C:\\\\ud83d\\\\u4f60"`,
		`"plain"`,
	} {
		var want string
		if err := json.Unmarshal([]byte(quoted), &want); err != nil {
			t.Fatal(err)
		}
		check := func(where, got string) {
			t.Helper()
			if got != want {
				t.Errorf("%s of %s = %q, want %q", where, quoted, got, want)
			}
		}

		for kind, field := range map[string]string{"codex delta": "delta", "codex text": "text"} {
			got, _ := extractCodexDelta([]byte(`{"threadId":"t","` + field + `":` + quoted + `}`))
			check(kind, got)
		}
		_, got, _ := parsePiRPCFrame([]byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":` + quoted + `}}`))
		check("pi delta", got)

		var assistant, reasoning, lastText strings.Builder
		sink := &pass11CaptureSink{assistant: &assistant, reasoning: &reasoning}
		p := &ACPProvider{}
		var mu sync.Mutex
		var state acpSessionState
		var usage protocol.SessionUsage
		for _, update := range []string{"agent_message_chunk", "agent_thought_chunk"} {
			raw := json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"` + update + `","content":{"type":"text","text":` + quoted + `}}}`)
			p.handleACPSessionNotification(raw, sink, &lastText, map[string]bool{}, map[string]*ACPToolCall{}, nil, "", &mu, &state, &usage, false, nil)
		}
		check("ACP answer", assistant.String())
		check("ACP last text", lastText.String())
		check("ACP reasoning", reasoning.String())

		h := acpHistory{tools: map[string]int{}}
		h.add(json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":` + quoted + `}}}`))
		if items := h.finish(); len(items) != 1 {
			t.Fatalf("history = %+v", items)
		} else {
			check("ACP history", items[0].Text)
		}

		assistant.Reset()
		turn := newTestMuseTurn(sink)
		turn.items["m1"] = msp.Item{ItemID: "m1", Kind: "agentMessage", Status: "inProgress"}
		turn.handleNotification(msp.Notification{Method: "item/delta", Params: json.RawMessage(`{"sessionId":"muse-s1","itemId":"m1","field":"text","delta":` + quoted + `}`)})
		check("Muse delta", assistant.String())

		want = strings.TrimSpace(want)
		lines := map[string]func(string) ([]protocol.TimelineItem, error){
			`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":` + quoted + `}]}}`:                             parseClaudeJSONLFile,
			`{"type":"user","message":{"role":"user","content":` + quoted + `}}`:                                                                parseClaudeJSONLFile,
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":` + quoted + `}]}}`: parseCodexJSONLFile,
			`{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":` + quoted + `}]}}`:                               parsePiJSONLFile,
		}
		for line, parse := range lines {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			items, err := parse(path)
			if err != nil || len(items) != 1 {
				t.Fatalf("items of %s = %+v, %v", line, items, err)
			}
			check("transcript "+line[:24], items[0].Text)
		}
	}
}

func newTestMuseTurn(sink EventSink) *museTurn {
	return &museTurn{nativeID: "muse-s1", sink: sink, items: map[string]msp.Item{}, emitted: map[string]string{}, started: map[string]bool{}, asked: map[string]bool{}}
}

// A delta for another field of an item leaves the text that streams into it alone.
func TestMuseTextGoesOnAfterADeltaOfAnotherField(t *testing.T) {
	for _, c := range []struct{ kind, field, other string }{
		{"agentMessage", "text", "output"},
		{"reasoning", "summary.0", "text"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			var assistant, reasoning strings.Builder
			turn := newTestMuseTurn(&pass11CaptureSink{assistant: &assistant, reasoning: &reasoning})
			turn.items["i1"] = msp.Item{ItemID: "i1", Kind: c.kind, Status: "inProgress"}
			for _, d := range [][2]string{{c.field, "one"}, {c.other, "aside"}, {c.field, " two"}, {c.field, " three"}} {
				turn.applyDelta("i1", d[0], d[1])
			}
			if got := assistant.String() + reasoning.String(); got != "one two three" {
				t.Errorf("shown = %q", got)
			}
			if c.kind != "agentMessage" {
				return
			}
			turn.mu.Lock()
			defer turn.mu.Unlock()
			if got := turn.currentLastTextLocked(); got != "one two three" {
				t.Errorf("last text = %q", got)
			}
		})
	}
}
