package chatview

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The app changes a held row in place while a call streams, and the chat's lists compare what they showed with what they are to show. A view into the rows would change along, so the end of a call would never reach the screen.
func TestShownRowsDoNotFollowTheTimeline(t *testing.T) {
	timeline := func(turns int) []protocol.TimelineRow {
		var rows []protocol.TimelineRow
		add := func(item protocol.TimelineItem) {
			rows = append(rows, protocol.TimelineRow{SessionID: "a", Sequence: int64(len(rows) + 1), Item: item})
		}
		for turn := range turns {
			id := fmt.Sprintf("t%d", turn)
			add(protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: id, Text: "Prepare the release"})
			for call := range 3 {
				add(protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: id, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: fmt.Sprintf("step %d", call)}})
			}
			if turn < turns-1 {
				add(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnID: id, Text: "Done."})
			}
		}
		rows[len(rows)-1].Item.ToolStatus = protocol.ToolCallRunning
		return rows
	}
	// The longer history goes through the cache of settled turns.
	for _, turns := range []int{1, 30} {
		for name, shown := range map[string]func(rows []protocol.TimelineRow) []*protocol.TimelineRow{
			"tool group": func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
				entries := ProjectReading(rows, DisplayCollapseTurns, true, nil, nil, nil)
				return entries[len(entries)-1].Calls
			},
			"work on a phone": func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
				entries := PhoneTurns(rows, true, true, nil)
				return entries[len(entries)-1].Steps
			},
			"list of steps": func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
				steps := Steps(rows)
				return viewRows(steps[len(steps)-1].Rows)
			},
		} {
			t.Run(fmt.Sprintf("%s after %d turns", name, turns), func(t *testing.T) {
				rows := timeline(turns)
				before := shown(rows)
				if n := len(before); n == 0 || before[n-1].Item.ToolStatus != protocol.ToolCallRunning {
					t.Fatalf("the running call is not shown last: %+v", before)
				}
				ended := rows[len(rows)-1]
				ended.Item.ToolStatus = protocol.ToolCallCompleted
				rows[len(rows)-1] = ended
				if got := before[len(before)-1].Item.ToolStatus; got != protocol.ToolCallRunning {
					t.Errorf("what was shown changed to %q with the timeline", got)
				}
				after := shown(rows)
				if got := after[len(after)-1].Item.ToolStatus; got != protocol.ToolCallCompleted {
					t.Errorf("the ended call shows as %q", got)
				}
			})
		}
	}
}
