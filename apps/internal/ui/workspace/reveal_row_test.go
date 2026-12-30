package workspace

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A jump to a row reaches it also inside a turn that is folded, and shows the row before one that the chat never shows.
func TestRevealReachesAFoldedTurn(t *testing.T) {
	s := startReading(t)
	var rows []protocol.TimelineRow
	add := func(item protocol.TimelineItem) int64 {
		seq := int64(len(rows) + 1)
		item.TurnID = fmt.Sprint("t-", (seq-1)/4)
		rows = append(rows, protocol.TimelineRow{SessionID: "a", Epoch: 1, Sequence: seq, Item: item})
		return seq
	}
	for turn := range 30 {
		add(protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("Prompt %d", turn)})
		add(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ProviderMessageID: fmt.Sprint("m-", turn), Text: fmt.Sprintf("On the way %d", turn)})
		add(protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: fmt.Sprint("c-", turn), ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make test"}})
		add(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ProviderMessageID: fmt.Sprint("n-", turn), Text: fmt.Sprintf("Answer %d", turn)})
	}
	s.Post(func() {
		_ = s.state.Chat.Display.Set(string(chatview.DisplayCollapseTurns))
		s.state.TimelineSignal("a").Set(rows)
		s.state.TimelineView("a").Loaded.Set(true)
	})
	s.open("a")
	const said = transcript + " >> text:On the way 9"
	if s.Exists(said) {
		t.Fatal("the turn is not folded")
	}
	// The second row of the tenth turn.
	s.Post(func() { s.state.TimelineView("a").RevealSeq.Set(9*4 + 2) })
	s.Settle()
	if !s.Exists(said) {
		t.Fatal("the turn stays folded")
	}
	if at, view := s.y(said), s.Find(transcript).WindowFrame(); at < view.Origin.Y || at > view.Origin.Y+view.Size.Height/2 {
		t.Fatalf("the message stands at %v in a view from %v of %v", at, view.Origin.Y, view.Size.Height)
	}
}
