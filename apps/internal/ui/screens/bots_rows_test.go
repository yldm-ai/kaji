//go:build !js

package screens

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBotRowsFilterParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	bot := protocol.Bot{ID: "b1", Name: "Ada", HomeSessionID: "se-1"}
	rows := []protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Hello"}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "   "}},
		{Sequence: 3, Retired: true, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Retired msg"}},
		{Sequence: 4, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Read"}},
		{Sequence: 5, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: " \t "}},
		{Sequence: 6, Retired: true, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Write"}},
		{Sequence: 7, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "Thinking"}},
		{Sequence: 8, Item: protocol.TimelineItem{Type: protocol.TimelineError, Text: "Boom"}},
		{Sequence: 9, Item: protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Text: "Stopped"}},
	}
	s.TimelineSignal(bot.HomeSessionID).Set(rows)

	seqs := func(list []protocol.TimelineRow) []int64 {
		out := make([]int64, len(list))
		for i := range list {
			out[i] = list[i].Sequence
		}
		return out
	}

	if got, want := seqs(BotRows(s, bot)), []int64{1, 4, 8, 9}; !slices.Equal(got, want) {
		t.Fatalf("BotRows = %v, want %v", got, want)
	}
	if got, want := seqs(BotMessageRows(s, bot)), []int64{1, 8, 9}; !slices.Equal(got, want) {
		t.Fatalf("BotMessageRows = %v, want %v", got, want)
	}
	if got, want := seqs(BotActivityRows(s, bot)), []int64{4}; !slices.Equal(got, want) {
		t.Fatalf("BotActivityRows = %v, want %v", got, want)
	}
	if got := BotRows(s, protocol.Bot{ID: "b2"}); got != nil {
		t.Fatalf("BotRows(no home session) = %v, want nil", got)
	}
}
