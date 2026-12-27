//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSubagentTranscriptOpensItsCalls goes from a subagent to the one it started and back, and opens what a command printed.
func TestSubagentTranscriptOpensItsCalls(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", ProviderSubagents: []protocol.ProviderSubagent{
			{ID: "outer", ParentSessionID: "a", Description: "Map the repo", Status: protocol.ProviderSubagentRunning},
			{ID: "inner", ParentSessionID: "a", ParentSubagentID: "outer", Description: "Read the store", Status: protocol.ProviderSubagentRunning},
		}}})
		rows := func(items ...protocol.TimelineItem) []protocol.TimelineRow {
			out := make([]protocol.TimelineRow, len(items))
			for i, it := range items {
				out[i] = protocol.TimelineRow{SessionID: "a", Sequence: int64(i + 1), Item: it}
			}
			return out
		}
		s.SubagentTimelineSignal("a", "outer").Set(rows(
			protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "Someone else reads the store."},
			protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Task", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, SubAgentID: "inner", Description: "Read the store"}},
			protocol.TimelineItem{Type: protocol.TimelineTodo, Todos: []protocol.TodoItem{{ID: "1", Content: "Read every package", Status: "pending"}}},
		))
		s.SubagentTimelineSignal("a", "inner").Set(rows(
			protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "ls store", Output: "store.go"}},
		))
		return SubagentTranscriptDialog(cx, s)
	}, nsgotest.Size(900, 700))
	app.Post(func() { s.SubagentViewer().Set(state.SubagentRef{ParentSessionID: "a", SubagentID: "outer"}) })
	const dialog = "id:subagent-transcript-dialog >> "
	app.WaitFor(dialog+"text:Someone else reads the store.", 3*time.Second)
	app.WaitFor(dialog+"text:Read every package", 3*time.Second)
	if app.Exists("id:subagent-transcript-back") {
		t.Error("a subagent of the session leads back to another one")
	}

	app.Press(dialog + "id:subagent-transcript-call")
	// The first row of the inner one takes the place of the thought of the outer one.
	app.WaitFor(dialog+"id:subagent-transcript-call >> text:ls store", 3*time.Second)
	app.WaitForGone(dialog+"text:Someone else reads the store.", 3*time.Second)
	app.Press(dialog + "id:subagent-transcript-call")
	app.WaitUntil(3*time.Second, func() bool {
		r := s.InspectedToolRow.GetUntracked()
		return r != nil && r.Item.Detail.Output == "store.go"
	})

	app.Press("id:subagent-transcript-back")
	app.WaitFor(dialog+"text:Someone else reads the store.", 3*time.Second)
}
