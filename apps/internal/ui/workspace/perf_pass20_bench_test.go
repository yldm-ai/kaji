//go:build !js

package workspace

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkNewTurnPages_50Turns measures 50 mounted finished replies reacting to tail timeline updates.
func BenchmarkNewTurnPages_50Turns(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})

	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	const turns = 50
	const rowsPerTurn = 20
	rows := make([]protocol.TimelineRow, 0, turns*rowsPerTurn+1)
	replyIndices := make([]int, 0, turns)
	var seq int64 = 1
	for turn := range turns {
		turnID := fmt.Sprintf("turn-%d", turn)
		rows = append(rows, protocol.TimelineRow{
			SessionID: "se-1", Sequence: seq, Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: turnID, Text: fmt.Sprintf("Prompt %d", turn)},
		})
		seq++
		for r := 1; r < rowsPerTurn-1; r++ {
			item := protocol.TimelineItem{
				Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Read", ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "internal/pkg/file.go"},
			}
			if r == 10 && turn%5 == 0 {
				item = protocol.TimelineItem{
					Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "WebFetch", ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: fmt.Sprintf("https://docs.example.com/turn/%d", turn)},
				}
			}
			rows = append(rows, protocol.TimelineRow{
				SessionID: "se-1", Sequence: seq, Timestamp: t0.Add(time.Duration(seq) * time.Second), Item: item,
			})
			seq++
		}
		replyIndices = append(replyIndices, len(rows))
		rows = append(rows, protocol.TimelineRow{
			SessionID: "se-1", Sequence: seq, Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type: protocol.TimelineAssistantMessage, TurnID: turnID, Text: fmt.Sprintf("Done %d", turn), TurnDurationMs: 1200,
			},
		})
		seq++
	}
	rows = append(rows, protocol.TimelineRow{
		SessionID: "se-1", Sequence: seq, Timestamp: t0.Add(time.Duration(seq) * time.Second),
		Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnID: "turn-live", Text: "Streaming...", Streaming: true},
	})

	sig := app.TimelineSignal("se-1")
	sig.Set(rows)
	sid := func() string { return "se-1" }
	getters := make([]func() []string, len(replyIndices))
	for i, idx := range replyIndices {
		row := rows[idx]
		getters[i] = NewTurnPages(cx, app, sid, func() protocol.TimelineRow { return row })
		_ = getters[i]()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		rows[len(rows)-1].Item.Text = fmt.Sprintf("Streaming chunk %d", i)
		sig.Set(rows)
		total := 0
		for _, g := range getters {
			total += len(g())
		}
		if total != 10 {
			b.Fatalf("got %d pages, want 10", total)
		}
	}
}
