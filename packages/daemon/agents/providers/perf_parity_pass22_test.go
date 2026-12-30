//go:build !js

package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass22ACPReplayFastPath(t *testing.T) {
	p := NewACPProvider(ACPProviderSpec{ID: "demo", Label: "Demo", Command: "demo"}, protocol.ProviderUserConf{})
	var (
		mu       sync.Mutex
		st       acpSessionState
		usage    protocol.SessionUsage
		lastText strings.Builder
	)
	sink := &pass11CaptureSink{assistant: &strings.Builder{}, reasoning: &strings.Builder{}}
	seenTools := map[string]bool{}
	toolCalls := map[string]*ACPToolCall{}

	// Replayed message chunk must be ignored.
	p.handleACPSessionNotification(
		json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old"}}}`),
		sink, &lastText, seenTools, toolCalls, nil, "", &mu, &st, &usage, true, nil,
	)
	if sink.assistant.Len() != 0 {
		t.Fatalf("expected replayed chunk ignored, got %q", sink.assistant.String())
	}

	// Replayed usage_update and current_mode_update must still apply.
	p.handleACPSessionNotification(
		json.RawMessage(`{"update":{"sessionUpdate":"usage_update","used":1200,"size":200000}}`),
		sink, &lastText, seenTools, toolCalls, nil, "", &mu, &st, &usage, true, nil,
	)
	if usage.ContextWindowUsed != 1200 || usage.ContextWindowMaxTokens != 200000 {
		t.Fatalf("unexpected usage after replay: %+v", usage)
	}
	p.handleACPSessionNotification(
		json.RawMessage(`{"update":{"sessionUpdate":"current_mode_update","currentModeId":"plan"}}`),
		sink, &lastText, seenTools, toolCalls, nil, "", &mu, &st, &usage, true, nil,
	)
	if st.CurrentModeID != "plan" {
		t.Fatalf("CurrentModeID = %q, want plan", st.CurrentModeID)
	}
}

func TestPass22ClaudeFastStreamToolStartAndNoopEvents(t *testing.T) {
	s := &claudeSession{}
	s.setTurnLocked(&claudeTurn{sink: benchSink{}})

	if !s.tryHandleFastStreamEvent([]byte(`{"type":"stream_event","session_id":"sess-42","parent_tool_use_id":null,"event":{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu-1","name":"Write"}}}`)) {
		t.Fatal("expected tool_use content_block_start to use fast path")
	}
	if len(s.live.tools) != 1 || s.live.tools[0].id != "tu-1" || s.live.tools[0].name != "Write" {
		t.Fatalf("unexpected live tools: %+v", s.live.tools)
	}
	if !s.tryHandleFastStreamEvent([]byte(`{"type":"stream_event","session_id":"sess-42","event":{"type":"content_block_stop","index":1}}`)) {
		t.Fatal("expected content_block_stop to use fast path")
	}
	if !s.tryHandleFastStreamEvent([]byte(`{"type":"stream_event","session_id":"sess-43","event":{"type":"message_stop"}}`)) {
		t.Fatal("expected message_stop to use fast path")
	}
	if s.providerSessionID != "sess-43" {
		t.Fatalf("providerSessionID = %q, want sess-43", s.providerSessionID)
	}
}

func TestPass22ReadSessionMetaParity(t *testing.T) {
	dir := t.TempDir()

	codexPath := filepath.Join(dir, "rollout.jsonl")
	codexData := strings.Join([]string{
		`{"type":"session_meta","payload":{"cwd":"/repo/work","originator":"codex"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions"}]}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"  Fix   the parser  "}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(codexPath, []byte(codexData), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, title, byKaji := readCodexSessionMeta(codexPath)
	if byKaji || cwd != "/repo/work" || title != "Fix the parser" {
		t.Fatalf("readCodexSessionMeta = (%q, %q, %v)", cwd, title, byKaji)
	}

	piPath := filepath.Join(dir, "pi.jsonl")
	piData := strings.Join([]string{
		`{"type":"session","cwd":"/repo/pi"}`,
		`{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Optimize streaming loop"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(piPath, []byte(piData), 0o600); err != nil {
		t.Fatal(err)
	}
	piCwd, piTitle := readPiSessionMeta(piPath)
	if piCwd != "/repo/pi" || piTitle != "Optimize streaming loop" {
		t.Fatalf("readPiSessionMeta = (%q, %q)", piCwd, piTitle)
	}
}
