//go:build !js

package sessioncmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAPromptIsPrintedOnce follows a session whose last rows were text alone. The prompt that comes next arrives again with its checkpoint when its turn ends, after a list of tasks in the same turn has changed.
func TestAPromptIsPrintedOnce(t *testing.T) {
	var out strings.Builder
	w := newTimelineWriter(&out, "", false, false)
	history := []protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "begin"}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "begun"}},
	}
	w.writeHistory(history[1:])
	w.rememberRows(history)
	row := func(seq int64, item protocol.TimelineItem) {
		w.handle(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &protocol.TimelineRow{Sequence: seq, Item: item}})
	}
	tasks := func(first string) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineTodo, Todos: []protocol.TodoItem{{Content: "a", Status: first}, {Content: "b", Status: "pending"}}}
	}
	row(3, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "go on"})
	row(4, tasks("pending"))
	row(5, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted})
	row(4, tasks("completed"))
	row(3, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "go on", CheckpointRef: "c1"})
	row(4, tasks("completed"))
	if got, want := out.String(), "begun\n[User] go on\n[Todo] 0/2 completed\n[Tool: Bash] completed\n[Todo] 1/2 completed\n"; got != want {
		t.Fatalf("printed\n%s\nwant\n%s", got, want)
	}
}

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

func TestLogsShowWhatWasAttachedAndWhatWasDecided(t *testing.T) {
	rows := []protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Attachments: []protocol.SessionAttachment{{Type: "file", Name: "a.txt"}}}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: protocol.AutoReviewBlock, ToolName: "Bash", Target: "rm -rf build", Reason: "it deletes files"}}},
		{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: protocol.AutoReviewAllow, ToolName: "Edit", PluginID: "notes"}}},
		{Sequence: 4, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "done"}},
	}
	decided := "[Permission] Auto review blocked Bash: rm -rf build (it deletes files)\n[Permission] Plugin notes approved Edit\n"
	for filter, want := range map[string]string{"": "[User] [a.txt]\n" + decided + "done\n", "permissions": decided} {
		var out strings.Builder
		newTimelineWriter(&out, filter, false, false).writeHistory(rows)
		if out.String() != want {
			t.Errorf("filter %q printed\n%s\nwant\n%s", filter, out.String(), want)
		}
	}
}
