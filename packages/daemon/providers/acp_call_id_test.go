//go:build !js

package providers

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Clients see the ID of a call, so one that an agent left out does not repeat a title that can hold a secret.
func TestCallWithoutIDDoesNotRepeatItsTitle(t *testing.T) {
	sink := &callSink{recordingSink: newRecordingSink()}
	const title = "deploy --token tok-9b1e57c3d2"
	raw := func(status string) []byte {
		return []byte(`{"update":{"sessionUpdate":"tool_call","title":"` + title + `","status":"` + status + `"}}`)
	}
	seen, calls := map[string]bool{}, map[string]*ACPToolCall{}
	p := &ACPProvider{}
	var last strings.Builder
	p.handleACPUpdate(raw("in_progress"), sink, &last, seen, calls, nil)
	p.handleACPUpdate(raw(string(protocol.ToolCallCompleted)), sink, &last, seen, calls, nil)
	if len(sink.calls) != 1 || sink.calls[0] != "tool "+acpCallID(title) || strings.Contains(sink.calls[0], "tok-") {
		t.Fatalf("one call without an ID is shown as %q", sink.calls)
	}
	if acpCallID("") != "" {
		t.Fatal("a call without a title got an ID")
	}
}
