//go:build !js

package providers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/msp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type pass11DiscardSink struct {
	assistantLen int
	reasoningLen int
}

func (s *pass11DiscardSink) OnReasoningDelta(text string)                             { s.reasoningLen += len(text) }
func (s *pass11DiscardSink) OnAssistantDelta(text string)                             { s.assistantLen += len(text) }
func (s *pass11DiscardSink) OnToolCallStart(string, string, *protocol.ToolCallDetail) {}
func (s *pass11DiscardSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {
}
func (s *pass11DiscardSink) OnTodos([]protocol.TodoItem)   {}
func (s *pass11DiscardSink) OnNotice(string, string)       {}
func (s *pass11DiscardSink) OnUsage(protocol.SessionUsage) {}

func BenchmarkPass11MuseTurn_StreamDeltas_500(b *testing.B) {
	const numDeltas = 500
	startParams, _ := json.Marshal(map[string]any{
		"sessionId": "muse-s1",
		"item": map[string]any{
			"itemId": "m1", "kind": "agentMessage", "status": "inProgress", "revision": 1, "text": "",
		},
	})
	reasonStartParams, _ := json.Marshal(map[string]any{
		"sessionId": "muse-s1",
		"item": map[string]any{
			"itemId": "r1", "kind": "reasoning", "status": "inProgress", "revision": 1, "summary": []string{""},
		},
	})
	deltas := make([]msp.Notification, 0, numDeltas+numDeltas/4)
	for i := range numDeltas / 4 {
		p, _ := json.Marshal(map[string]any{
			"sessionId": "muse-s1",
			"itemId":    "r1",
			"field":     "summary.0",
			"delta":     fmt.Sprintf("step %d checking invariants; ", i),
		})
		deltas = append(deltas, msp.Notification{Method: "item/delta", Params: p})
	}
	for i := range numDeltas {
		p, _ := json.Marshal(map[string]any{
			"sessionId": "muse-s1",
			"itemId":    "m1",
			"field":     "text",
			"delta":     fmt.Sprintf("token-%03d of the streamed assistant response ", i),
		})
		deltas = append(deltas, msp.Notification{Method: "item/delta", Params: p})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sink := &pass11DiscardSink{}
		t := &museTurn{
			nativeID: "muse-s1",
			sink:     sink,
			items:    make(map[string]msp.Item),
			emitted:  make(map[string]string),
			started:  make(map[string]bool),
			asked:    make(map[string]bool),
		}
		t.handleNotification(msp.Notification{Method: "item/started", Params: reasonStartParams})
		t.handleNotification(msp.Notification{Method: "item/started", Params: startParams})
		for _, n := range deltas {
			t.handleNotification(n)
		}
		if sink.assistantLen == 0 || sink.reasoningLen == 0 {
			b.Fatalf("missing deltas: assistant=%d reasoning=%d", sink.assistantLen, sink.reasoningLen)
		}
	}
}

func TestPass11MuseTurnStreamParity(t *testing.T) {
	var gotAssistant, gotReasoning strings.Builder
	sink := &pass11CaptureSink{assistant: &gotAssistant, reasoning: &gotReasoning}
	turn := &museTurn{
		nativeID: "muse-s1",
		sink:     sink,
		items:    make(map[string]msp.Item),
		emitted:  make(map[string]string),
		started:  make(map[string]bool),
		asked:    make(map[string]bool),
	}
	send := func(method string, payload map[string]any) {
		b, _ := json.Marshal(payload)
		turn.handleNotification(msp.Notification{Method: method, Params: b})
	}
	// Ignored child session event must not affect output.
	send("item/delta", map[string]any{"sessionId": "other-child", "itemId": "m1", "field": "text", "delta": "ignored"})
	send("item/started", map[string]any{"sessionId": "muse-s1", "item": map[string]any{"itemId": "r1", "kind": "reasoning", "status": "inProgress", "revision": 1, "summary": []string{"first"}}})
	send("item/delta", map[string]any{"sessionId": "muse-s1", "itemId": "r1", "field": "summary.0", "delta": " step"})
	send("item/delta", map[string]any{"sessionId": "muse-s1", "itemId": "r1", "field": "summary.1", "delta": "second"})
	send("item/completed", map[string]any{"sessionId": "muse-s1", "item": map[string]any{"itemId": "r1", "kind": "reasoning", "status": "completed", "revision": 2, "summary": []string{"first step", "second!"}}})
	send("item/started", map[string]any{"sessionId": "muse-s1", "item": map[string]any{"itemId": "m1", "kind": "agentMessage", "status": "inProgress", "revision": 1, "text": "Hello"}})
	send("item/delta", map[string]any{"sessionId": "muse-s1", "itemId": "m1", "field": "text", "delta": ", world"})
	send("item/delta", map[string]any{"sessionId": "muse-s1", "itemId": "m1", "field": "", "delta": "!"})
	turn.mu.Lock()
	midText := turn.currentLastTextLocked()
	turn.mu.Unlock()
	if midText != "Hello, world!" {
		t.Fatalf("midText = %q, want %q", midText, "Hello, world!")
	}
	send("item/completed", map[string]any{"sessionId": "muse-s1", "item": map[string]any{"itemId": "m1", "kind": "agentMessage", "status": "completed", "revision": 2, "text": "Hello, world! Done."}})
	if gotReasoning.String() != "first step\nsecond!" {
		t.Fatalf("reasoning = %q, want %q", gotReasoning.String(), "first step\nsecond!")
	}
	if gotAssistant.String() != "Hello, world! Done." {
		t.Fatalf("assistant = %q, want %q", gotAssistant.String(), "Hello, world! Done.")
	}
}

// An addition to an earlier part of the reasoning cannot be shown any more, and nothing that was shown comes a second time.
func TestMuseReasoningIsNotRepeated(t *testing.T) {
	var assistant, reasoning strings.Builder
	turn := &museTurn{
		nativeID: "muse-s1",
		sink:     &pass11CaptureSink{assistant: &assistant, reasoning: &reasoning},
		items:    make(map[string]msp.Item),
		emitted:  make(map[string]string),
		started:  make(map[string]bool),
		asked:    make(map[string]bool),
	}
	send := func(method string, payload map[string]any) {
		b, _ := json.Marshal(payload)
		turn.handleNotification(msp.Notification{Method: method, Params: b})
	}
	send("item/started", map[string]any{"sessionId": "muse-s1", "item": map[string]any{"itemId": "r1", "kind": "reasoning", "status": "inProgress", "revision": 1}})
	for _, d := range [][2]string{{"summary.0", "first"}, {"summary.1", "second"}, {"summary.0", " step"}, {"summary.1", " step"}} {
		send("item/delta", map[string]any{"sessionId": "muse-s1", "itemId": "r1", "field": d[0], "delta": d[1]})
	}
	send("item/completed", map[string]any{"sessionId": "muse-s1", "item": map[string]any{"itemId": "r1", "kind": "reasoning", "status": "completed", "revision": 2, "summary": []string{"first step", "second step"}}})
	if got := reasoning.String(); got != "first\nsecond" {
		t.Fatalf("reasoning = %q", got)
	}
}

type pass11CaptureSink struct {
	assistant *strings.Builder
	reasoning *strings.Builder
}

func (s *pass11CaptureSink) OnReasoningDelta(text string)                             { s.reasoning.WriteString(text) }
func (s *pass11CaptureSink) OnAssistantDelta(text string)                             { s.assistant.WriteString(text) }
func (s *pass11CaptureSink) OnToolCallStart(string, string, *protocol.ToolCallDetail) {}
func (s *pass11CaptureSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {
}
func (s *pass11CaptureSink) OnTodos([]protocol.TodoItem)   {}
func (s *pass11CaptureSink) OnNotice(string, string)       {}
func (s *pass11CaptureSink) OnUsage(protocol.SessionUsage) {}

func BenchmarkPass11ParseOMPForm(b *testing.B) {
	htmlForm := `<form>
		<h2>Deployment Configuration</h2>
		<p>Choose how to deploy   the   release   to   production.<br>Review the options carefully.</p>
		<ul>
			<li>Zero-downtime rolling update</li>
			<li>Automatic health checks</li>
			<li>Canary traffic shifting</li>
		</ul>
		<table>
			<tr><th>Region</th><th>Capacity</th><th>Latency</th></tr>
			<tr><td>us-east-1</td><td>120 pods</td><td>14ms</td></tr>
			<tr><td>eu-west-1</td><td>80 pods</td><td>22ms</td></tr>
		</table>
		<fieldset>
			<legend>Target Environment</legend>
			<label><input type="radio" name="env" value="staging" checked> Staging   Cluster</label>
			<label><input type="radio" name="env" value="prod"> Production   Cluster</label>
			<label><input type="radio" name="env" value="canary"> Canary   Cluster</label>
		</fieldset>
		<fieldset>
			<legend>Features to Enable</legend>
			<label><input type="checkbox" name="features" value="metrics" checked> Detailed Metrics</label>
			<label><input type="checkbox" name="features" value="tracing"> Distributed Tracing</label>
			<label><input type="checkbox" name="features" value="alerts" checked> PagerDuty Alerts</label>
		</fieldset>
		<label for="region">Primary Region</label>
		<select id="region" name="region" required>
			<option value="us-east-1">  US East (Virginia) </option>
			<option value="eu-west-1" selected> EU West (Ireland) </option>
			<option value="ap-northeast-1"> AP Northeast (Tokyo) </option>
		</select>
		<label for="notes">Release Notes</label>
		<textarea id="notes" name="notes" placeholder="Enter release notes">
Initial summary line
Second detail line</textarea>
		<label for="token">Deploy Token</label>
		<input id="token" type="password" name="token" placeholder="secret">
	</form>`
	b.SetBytes(int64(len(htmlForm)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		form, err := parseOMPForm(htmlForm)
		if err != nil || len(form.fields) != 5 {
			b.Fatalf("parseOMPForm: err=%v fields=%d", err, len(form.fields))
		}
	}
}

func BenchmarkPass11ParseClaudeJSONLFile(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "claude-session.jsonl")
	var sb strings.Builder
	for i := range 150 {
		// Realistic mix: progress / sidechain / meta noise + user + assistant thinking/tool_use/text + tool_result
		fmt.Fprintf(&sb, `{"type":"progress","data":{"step":%d,"message":"working..."}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"subagent reply %d"}]}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"user","message":{"role":"user","content":"Investigate issue %d in the daemon package"}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Checking files for issue %d"},{"type":"tool_use","id":"call_%d","name":"Read","input":{"file_path":"packages/daemon/server/server.go"}},{"type":"text","text":"I found the root cause for issue %d and prepared a fix."}]}}`+"\n", i, i, i)
		fmt.Fprintf(&sb, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_%d","content":"package server\nfunc main() {}"}]}}`+"\n", i)
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(sb.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := parseClaudeJSONLFile(path)
		if err != nil || len(items) != 600 {
			b.Fatalf("parseClaudeJSONLFile: err=%v len=%d", err, len(items))
		}
	}
}

func BenchmarkPass11ParseCodexJSONLFile(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "codex-rollout.jsonl")
	var sb strings.Builder
	for i := range 150 {
		fmt.Fprintf(&sb, `{"type":"event_msg","payload":{"type":"user_message","message":"Fix bug %d in router"}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Fix bug %d in router"}]}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"response_item","payload":{"type":"function_call","call_id":"fc_%d","name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}"}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"response_item","payload":{"type":"function_call_output","call_id":"fc_%d","output":"ok github.com/yldm-ai/kaji/packages/relay 0.2s"}}`+"\n", i)
		fmt.Fprintf(&sb, `{"type":"event_msg","payload":{"type":"agent_message","message":"Fixed bug %d and verified tests pass."}}`+"\n", i)
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(sb.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := parseCodexJSONLFile(path)
		if err != nil || len(items) != 450 {
			b.Fatalf("parseCodexJSONLFile: err=%v len=%d", err, len(items))
		}
	}
}
