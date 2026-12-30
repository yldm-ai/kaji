package chatview

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// randomRow is what an agent may add to its turn.
func randomRow(r *rand.Rand, seq int64, turnID string) protocol.TimelineRow {
	tool := func(name string, d *protocol.ToolCallDetail) protocol.TimelineItem {
		status := []protocol.ToolCallStatus{protocol.ToolCallRunning, protocol.ToolCallCompleted, protocol.ToolCallFailed}[r.IntN(3)]
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: name, ToolStatus: status, Detail: d}
	}
	file := func(kind protocol.ToolCallDetailType) *protocol.ToolCallDetail {
		return &protocol.ToolCallDetail{Type: kind, FilePath: fmt.Sprintf("file%d.go", r.IntN(4))}
	}
	var item protocol.TimelineItem
	switch n := r.IntN(40); {
	case n < 8:
		item = protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "thinking"}
	case n < 14:
		item = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "reply"}
	case n < 18:
		item = tool("Read", file(protocol.ToolDetailRead))
	case n < 21:
		item = tool("Edit", file(protocol.ToolDetailEdit))
	case n < 23:
		item = tool("Write", file(protocol.ToolDetailWrite))
	case n < 26:
		item = tool("Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test"})
	case n < 28:
		item = tool("Grep", &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "x"})
	case n == 28:
		item = tool("mcp__web_search", nil)
	case n == 29:
		item = tool("custom", nil)
	case n == 30:
		item = tool("plan", &protocol.ToolCallDetail{Type: protocol.ToolDetailPlan})
	case n == 31:
		item = tool([]string{"speak", "checks_given_up", "ExitPlanMode", "plan_approval"}[r.IntN(4)], nil)
	case n == 32:
		item = tool("Task", &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent})
	case n == 33:
		item = protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "one more thing"}
	case n == 34:
		item = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "done", TurnDurationMs: 1 + r.Int64N(1e6)}
	case n == 35:
		item = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "changed", TurnDiff: &protocol.TurnDiffStat{Files: r.IntN(3)}}
	default:
		item = protocol.TimelineItem{Type: []protocol.TimelineItemType{protocol.TimelineTodo, protocol.TimelineError, protocol.TimelineNotification, protocol.TimelineCompaction, protocol.TimelineAutoReview, protocol.TimelineQuestion, protocol.TimelineVisual, protocol.TimelinePromptCanceled}[r.IntN(8)], Text: "other"}
	}
	item.TurnID = turnID
	return protocol.TimelineRow{Sequence: seq, Timestamp: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(seq) * time.Duration(1+r.IntN(400)) * time.Second), Item: item}
}

// TestALongTurnLooksTheSameWhileItStreams compares what the chat keeps between two updates of a long turn with the projection from the start, on the desktop and on the phone.
func TestALongTurnLooksTheSameWhileItStreams(t *testing.T) {
	for seed := range uint64(streamSeeds) {
		r := rand.New(rand.NewPCG(seed, 1))
		turnID := []string{"", "turn"}[r.IntN(2)]
		rows := []protocol.TimelineRow{{Sequence: 1, Timestamp: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: turnID, Text: "go"}}}
		for i := range 60 + r.IntN(8) {
			row := randomRow(r, int64(i+2), turnID)
			// A prompt after the first rows leaves the turn before it settled, which other tests cover.
			for i > 25 && isTurnTriggerPtr(&row) || hiddenByApprovalPtr(&row) && r.IntN(20) > 0 {
				row = randomRow(r, int64(i+2), turnID)
			}
			rows = append(rows, row)
		}
		var shown, shownCopy []Entry
		for step := range 30 {
			// The state takes a copy of the rows for most updates and writes into the kept ones for others.
			if r.IntN(3) > 0 {
				rows = slices.Clone(rows)
			}
			last := &rows[len(rows)-1]
			switch n := r.IntN(10); {
			case n < 4:
				last.Item.Text += " more"
			case n < 6 && last.Item.Type == protocol.TimelineToolCall:
				last.Item.ToolStatus = protocol.ToolCallCompleted
			case n == 6:
				// One of several calls that run at once ends before the last one.
				if earlier := &rows[len(rows)-1-r.IntN(20)]; earlier.Item.Type == protocol.TimelineToolCall {
					earlier.Item.ToolStatus = protocol.ToolCallCompleted
				}
			default:
				rows = append(rows, randomRow(r, last.Sequence+1, turnID))
			}
			working := r.IntN(4) > 0
			folded := func(int64) bool { return seed%2 == 0 }
			for _, display := range []Display{DisplayFull, DisplayCollapseToolCalls, DisplayCollapseTurns} {
				got, want := ProjectReading(rows, display, true, folded, nil, nil), uncachedProjectReading(rows, display, true, folded, nil, nil)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("seed %d, step %d, display %v: the chat differs from its projection after %s: %s", seed, step, display, describeRow(rows[len(rows)-1]), firstDifference(got, want))
				}
				if !reflect.DeepEqual(shown, shownCopy) {
					t.Fatalf("seed %d, step %d, display %v: an update changed the entries of the one before: %s", seed, step, display, firstDifference(shown, shownCopy))
				}
				shown, shownCopy = got, slices.Clone(got)
			}
			got := PhoneTurns(rows, true, working, folded)
			want := appendPhoneTurnsSlice(nil, nil, keepVisible(rows), time.Time{}, true, working, folded)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d, step %d: the phone differs from its projection after %s: %s", seed, step, describeRow(rows[len(rows)-1]), firstDifference(got, want))
			}
		}
	}
}

const streamSeeds = 100

func describeRow(r protocol.TimelineRow) string {
	return fmt.Sprintf("%s %s %s", r.Item.Type, r.Item.ToolName, r.Item.ToolStatus)
}

func firstDifference[E any](got, want []E) string {
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			return fmt.Sprintf("entry %d of %d is %+v, want %+v", i, len(want), got[i], want[i])
		}
	}
	return fmt.Sprintf("%d entries, want %d", len(got), len(want))
}
