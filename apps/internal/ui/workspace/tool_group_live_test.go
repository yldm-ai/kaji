package workspace

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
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

// A file that the model writes grows on screen in a long conversation too, whose settled part is not projected again.
func TestALongConversationShowsAFileWhileItIsWritten(t *testing.T) {
	s := startReading(t)
	var rows []protocol.TimelineRow
	for seq := int64(1); seq <= 80; seq++ {
		item := protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("Reply %d.", seq)}
		if seq%10 == 0 {
			item = protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("Prompt %d", seq)}
		}
		rows = append(rows, protocol.TimelineRow{SessionID: "a", Sequence: seq, Item: item})
	}
	write := func(lines int) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Sequence: 81, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Write", CallID: "write", ToolStatus: protocol.ToolCallRunning,
			Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "docs/upgrade.md", Writing: &protocol.ToolWriting{Lines: lines, Tail: fmt.Sprintf("line %d", lines)}}}}
	}
	timeline := s.state.TimelineSignal("a")
	s.Post(func() {
		_ = s.state.Chat.Display.Set(string(chatview.DisplayCollapseTurns))
		s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Status: protocol.SessionStatusRunning}})
		timeline.Set(append(rows, write(3)))
		s.state.TimelineView("a").Loaded.Set(true)
		s.state.SelectedSessionID.Set("a")
	})
	s.Settle()
	for _, lines := range []int{3, 12, 40} {
		s.Post(func() {
			// As a streamed row does, in place.
			rows := timeline.GetUntracked()
			rows[80] = write(lines)
			timeline.Set(rows)
		})
		s.Settle()
		if got := s.Find(transcript + " >> id:tool-writing-lines").Text; got != fmt.Sprintf("+%d", lines) {
			t.Errorf("with %d lines written the call shows %q", lines, got)
		}
		if !s.Exists(fmt.Sprintf("%s >> id:tool-writing >> text:line %d", transcript, lines)) {
			t.Errorf("the last of %d written lines does not show", lines)
		}
	}
}
