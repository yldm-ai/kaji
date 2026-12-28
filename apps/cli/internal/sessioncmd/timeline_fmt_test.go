//go:build !js

package sessioncmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLogsDriveNoTerminal prints what an agent and its tools wrote, at once and in parts: none of it may drive the terminal, and the structured form keeps all of it.
func TestLogsDriveNoTerminal(t *testing.T) {
	const clip = "\x1b]52;c;Y3VybA==\x07"
	drives := func(s string) bool { return strings.ContainsAny(s, "\x1b\x07\r\u009b") }
	for _, item := range []protocol.TimelineItem{
		{Type: protocol.TimelineAssistantMessage, Text: "done" + clip},
		{Type: protocol.TimelineError, Text: "\rfine" + clip},
		{Type: protocol.TimelineToolCall, ToolName: "Bash" + clip, Detail: &protocol.ToolCallDetail{Command: "rm -rf x\r\x1b[2Kls", Output: "a" + clip}},
	} {
		if got := formatTimelineItem(item); got == "" || drives(got) {
			t.Errorf("%s is printed as %q", item.Type, got)
		}
	}
	for _, structured := range []bool{false, true} {
		var out strings.Builder
		w := newTimelineWriter(&out, "", structured, true)
		text := ""
		for i, part := range []string{"done \x1b", "]52;c;Y3VybA==", "\x07 and more"} {
			text += part
			w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Delta: part, Row: &protocol.TimelineRow{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: text, Streaming: i < 2}}})
		}
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTurnFailed, Error: "no" + clip})
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamPermissionRequested, Permission: &protocol.SessionPermissionRequest{ID: "p1", ToolName: "Bash" + clip, Command: "ls \x1b]0; && rm -rf ~\x07"}})
		if got := out.String(); !structured && !strings.Contains(got, "ls ]0; && rm -rf ~") {
			t.Errorf("the request hides a part of the command: %q", got)
		}
		if got := out.String(); drives(got) || !strings.Contains(got, "and more") || structured != strings.Contains(got, `\u001b`) {
			t.Errorf("structured %v: the parts are printed as %q", structured, got)
		}
	}
}
