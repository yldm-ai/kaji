//go:build !js

package providers

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ollama/ollama/api"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass19GJSONObjectToMapParity(t *testing.T) {
	cases := []string{
		`{"file_path":"pkg/a.go","line":42,"ok":true,"fail":false,"nilv":null}`,
		`{"cmd":"echo \"hi\"\nline2","nested":{"a":[1,2,3],"b":"x"}}`,
		`{"arr":[1,"two",true]}`,
	}
	for _, raw := range cases {
		got := gjsonObjectToMap(gjson.Parse(raw))
		var want map[string]any
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("json.Unmarshal(%s): %v", raw, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("raw=%s\ngot  = %#v\nwant = %#v", raw, got, want)
		}
	}
	if got := gjsonObjectToMap(gjson.Parse(`"not-an-object"`)); got != nil {
		t.Fatalf("non-object returned %#v, want nil", got)
	}
}

func TestPass19ClaudeAndCodexJSONLHistoryEdgeCases(t *testing.T) {
	dir := t.TempDir()

	// Claude JSONL: sidechain & isMeta skipped, flat + nested tool_use RawInput preserved.
	claudePath := filepath.Join(dir, "claude.jsonl")
	claudeContent := strings.Join([]string{
		`{"type":"user","isSidechain":true,"message":{"role":"user","content":"ignored sidechain"}}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"ignored meta"}}`,
		`{"type":"user","message":{"role":"user","content":"real question"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"a.go","offset":10}},{"type":"tool_use","id":"t2","name":"Custom","input":{"tags":["x","y"],"meta":{"k":"v"}}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok-1"},{"type":"tool_result","tool_use_id":"t2","content":"ok-2","is_error":true}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(claudePath, []byte(claudeContent), 0o600); err != nil {
		t.Fatal(err)
	}
	cItems, err := parseClaudeJSONLFile(claudePath)
	if err != nil {
		t.Fatalf("parseClaudeJSONLFile: %v", err)
	}
	if len(cItems) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(cItems), cItems)
	}
	if cItems[0].Text != "real question" {
		t.Fatalf("item[0].Text = %q", cItems[0].Text)
	}
	if cItems[1].Detail == nil || cItems[1].Detail.FilePath != "a.go" || cItems[1].Detail.RawInput["offset"] != float64(10) || cItems[1].Detail.Output != "ok-1" {
		t.Fatalf("unexpected tool 1 detail: %+v", cItems[1].Detail)
	}
	if cItems[2].ToolStatus != protocol.ToolCallFailed || cItems[2].Detail == nil || cItems[2].Detail.Output != "ok-2" {
		t.Fatalf("unexpected tool 2: %+v", cItems[2])
	}
	if _, ok := cItems[2].Detail.RawInput["meta"].(map[string]any); !ok {
		t.Fatalf("nested RawInput lost: %#v", cItems[2].Detail.RawInput)
	}

	// Codex JSONL: event_msg suppresses duplicate response_item messages regardless of order.
	codexPath := filepath.Join(dir, "codex.jsonl")
	codexContent := strings.Join([]string{
		`{"type":"event_msg","payload":{"type":"user_message","message":"ev user 1"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"model user 1"}]}}`,
		`{"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{\"cmd\":\"echo hi\",\"timeout\":5}"}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"hi"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"model assistant 1"}]}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"ev assistant 1"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(codexPath, []byte(codexContent), 0o600); err != nil {
		t.Fatal(err)
	}
	cxItems, err := parseCodexJSONLFile(codexPath)
	if err != nil {
		t.Fatalf("parseCodexJSONLFile: %v", err)
	}
	if len(cxItems) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(cxItems), cxItems)
	}
	if cxItems[0].Text != "ev user 1" || cxItems[2].Text != "ev assistant 1" {
		t.Fatalf("unexpected codex messages: %+v", cxItems)
	}
	if cxItems[1].Detail == nil || cxItems[1].Detail.Command != "echo hi" || cxItems[1].Detail.Output != "hi" || cxItems[1].Detail.RawInput["timeout"] != float64(5) {
		t.Fatalf("unexpected codex tool detail: %+v", cxItems[1].Detail)
	}
}

func TestPass19ParsePiRPCFrameEdgeCases(t *testing.T) {
	cases := []struct {
		raw       string
		wantKind  uint8
		wantDelta string
		wantOK    bool
	}{
		{raw: `  {"assistantMessageEvent":{"delta":"reordered","type":"text_delta"},"type":"message_update"}  `, wantKind: piFrameTextDelta, wantDelta: "reordered", wantOK: true},
		{raw: `{"type":"message_update","message":{"role":"assistant","content":[]}}`, wantKind: piFrameOtherMessageUpdate, wantOK: true},
		{raw: `{"id":"kaji-2","type":"response","success":true}`, wantKind: piFrameResponse, wantOK: true},
		{raw: `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"step\n2"}}`, wantKind: piFrameThinkingDelta, wantDelta: "step\n2", wantOK: true},
		{raw: `{"type":"agent_end"}`, wantKind: piFrameUnknown, wantOK: false},
	}
	for _, tc := range cases {
		kind, delta, ok := parsePiRPCFrame([]byte(tc.raw))
		if ok != tc.wantOK || kind != tc.wantKind || delta != tc.wantDelta {
			t.Fatalf("raw=%s got (%d,%q,%v) want (%d,%q,%v)", tc.raw, kind, delta, ok, tc.wantKind, tc.wantDelta, tc.wantOK)
		}
	}
}

func TestPass19CodexTurnTokensInlineAndOverflow(t *testing.T) {
	var c codexTurnTokens
	mk := func(tid, turnID string, lastIn, lastOut, totIn, totOut int) json.RawMessage {
		b, _ := json.Marshal(map[string]any{
			"threadId": tid,
			"turnId":   turnID,
			"tokenUsage": map[string]any{
				"last":               map[string]any{"inputTokens": lastIn, "cachedInputTokens": 0, "outputTokens": lastOut, "totalTokens": lastIn + lastOut},
				"total":              map[string]any{"inputTokens": totIn, "cachedInputTokens": 0, "outputTokens": totOut, "totalTokens": totIn + totOut},
				"modelContextWindow": 128000,
			},
		})
		return b
	}
	// Main thread + 5 subagents exercises both inline[4] and extra overflow slice.
	u, ok := c.observe(mk("main", "t1", 100, 20, 100, 20), "main", "t1")
	if !ok || u.InputTokens != 100 || u.OutputTokens != 20 || u.ContextWindowMaxTokens != 128000 || u.ContextWindowUsed != 120 {
		t.Fatalf("main observe: u=%+v ok=%v", u, ok)
	}
	for i := 1; i <= 5; i++ {
		tid := "sub-" + string(rune('0'+i))
		u, ok = c.observe(mk(tid, "st", 10, 5, 10, 5), "main", "t1")
		if !ok {
			t.Fatalf("sub %d not ok", i)
		}
	}
	if u.InputTokens != 150 || u.OutputTokens != 45 {
		t.Fatalf("after 5 subagents: got %+v, want input=150 output=45", u)
	}
	// Update overflow thread sub-5 again.
	u, ok = c.observe(mk("sub-5", "st", 15, 5, 25, 10), "main", "t1")
	if !ok || u.InputTokens != 165 || u.OutputTokens != 50 {
		t.Fatalf("after sub-5 update: got %+v, want input=165 output=50", u)
	}
}

func TestPass19OllamaStreamParity(t *testing.T) {
	var buf bytes.Buffer
	s := ollamaStream{w: &buf, id: "chatcmpl-test", usage: true}
	if err := s.write(api.ChatResponse{
		Model:   "qwen3:8b",
		Message: api.Message{Role: "assistant", Content: "hello"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.write(api.ChatResponse{
		Model:   "qwen3:8b",
		Message: api.Message{Role: "assistant"},
		Done:    true,
	}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 SSE events, got %d:\n%s", len(lines), buf.String())
	}
	for i, ev := range lines {
		if !strings.HasPrefix(ev, "data: ") {
			t.Fatalf("event %d missing data prefix: %q", i, ev)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(ev, "data: ")), &m); err != nil {
			t.Fatalf("event %d invalid JSON: %v (%q)", i, err, ev)
		}
		if m["id"] != "chatcmpl-test" {
			t.Fatalf("event %d id = %v", i, m["id"])
		}
	}
}
