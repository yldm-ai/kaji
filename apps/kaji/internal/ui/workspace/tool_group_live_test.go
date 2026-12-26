package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The last call of a group shows its end when it ends, not only with the next call or the end of the turn.
func TestTheLastCallOfAGroupShowsItsEnd(t *testing.T) {
	s := startReading(t)
	call := func(seq int64, command string, status protocol.ToolCallStatus) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", CallID: command, ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command}}}
	}
	timeline := s.state.TimelineSignal("a")
	s.Post(func() {
		_ = s.state.Chat.Display.Set(string(chatview.DisplayCollapseTurns))
		s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Status: protocol.SessionStatusRunning}})
		timeline.Set([]protocol.TimelineRow{
			{SessionID: "a", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Prepare the release"}},
			call(2, "go vet ./...", protocol.ToolCallCompleted), call(3, "go test ./...", protocol.ToolCallRunning),
		})
		s.state.SelectedSessionID.Set("a")
	})
	s.Settle()
	const running, completed = transcript + " >> role:button Bash, Running", transcript + " >> role:button Bash, Completed"
	if r, c := len(s.Query(running)), len(s.Query(completed)); r != 1 || c != 1 {
		t.Fatalf("while the second call runs %d calls show as running and %d as completed, want 1 and 1", r, c)
	}
	s.Post(func() {
		// As a streamed row does, in place.
		rows := timeline.GetUntracked()
		rows[2] = call(3, "go test ./...", protocol.ToolCallCompleted)
		timeline.Set(rows)
	})
	s.Settle()
	if r, c := len(s.Query(running)), len(s.Query(completed)); r != 0 || c != 2 {
		t.Errorf("after both calls ended %d show as running and %d as completed, want 0 and 2", r, c)
	}
}
