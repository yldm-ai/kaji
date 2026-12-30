//go:build !js

package chatview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchTurnPagesRows(turns, rowsPerTurn int) ([]protocol.TimelineRow, []int64) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rows := make([]protocol.TimelineRow, 0, turns*rowsPerTurn)
	replySeqs := make([]int64, 0, turns)
	var seq int64 = 1
	for turn := range turns {
		turnID := fmt.Sprintf("turn-%d", turn)
		rows = append(rows, protocol.TimelineRow{
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:   protocol.TimelineUserMessage,
				TurnID: turnID,
				Text:   fmt.Sprintf("Research topic %d", turn),
			},
		})
		seq++
		for r := 1; r < rowsPerTurn-1; r++ {
			var item protocol.TimelineItem
			switch r % 7 {
			case 0:
				item = protocol.TimelineItem{Type: protocol.TimelineReasoning, TurnID: turnID, Text: "Analyzing"}
			case 1:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Read", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "internal/pkg/file.go"}}
			case 2:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "internal/pkg/file.go"}}
			case 3:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}}
			case 4:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "Grep", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "TurnPages"}}
			case 5:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "WebFetch", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: fmt.Sprintf("https://docs.example.com/guide/%d#sec-%d", turn%5, r)}}
			case 6:
				item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: turnID, ToolName: "mcp__kaji__browser_navigate", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"url": fmt.Sprintf("https://api.example.com/v1/item/%d", r)}}}
			}
			rows = append(rows, protocol.TimelineRow{
				Sequence:  seq,
				Timestamp: t0.Add(time.Duration(seq) * time.Second),
				Item:      item,
			})
			seq++
		}
		rows = append(rows, protocol.TimelineRow{
			Sequence:  seq,
			Timestamp: t0.Add(time.Duration(seq) * time.Second),
			Item: protocol.TimelineItem{
				Type:           protocol.TimelineAssistantMessage,
				TurnID:         turnID,
				Text:           fmt.Sprintf("Completed turn %d.", turn),
				TurnDurationMs: 2400,
			},
		})
		replySeqs = append(replySeqs, seq)
		seq++
	}
	return rows, replySeqs
}

func BenchmarkTurnPages_2000Rows(b *testing.B) {
	rows, replySeqs := makeBenchTurnPagesRows(100, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		seq := replySeqs[i%len(replySeqs)]
		pages := TurnPages(rows, seq)
		if len(pages) == 0 {
			b.Fatal("expected pages")
		}
	}
}

func BenchmarkTurnPages_2000Rows_NoWebTools(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	replySeqs := make([]int64, 0, 100)
	for i := range rows {
		if rows[i].Item.Type == protocol.TimelineAssistantMessage {
			rows[i].Item.TurnDurationMs = 1500
			replySeqs = append(replySeqs, rows[i].Sequence)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		seq := replySeqs[i%len(replySeqs)]
		if pages := TurnPages(rows, seq); len(pages) != 0 {
			b.Fatalf("expected no pages, got %v", pages)
		}
	}
}

func BenchmarkImages_MarkdownDoc(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("# Architecture Overview\n\n")
	for i := range 12 {
		fmt.Fprintf(&sb, "## Section %d\n\nHere is a **summary** with *emphasis*, `inline_code`, and a [reference](https://example.com/%d).\n\n", i, i)
		sb.WriteString("- Bullet item one with details\n- Bullet item two with nested context\n")
		if i%2 == 0 {
			fmt.Fprintf(&sb, "  - ![diagram-%d](assets/diagram-%d.png)\n", i, i)
		}
		sb.WriteString("\n> Note: verify layout stability and allocation budgets.\n\n")
		if i%3 == 0 {
			fmt.Fprintf(&sb, "| Preview | Link |\n| --- | --- |\n| [![thumb-%d](thumbs/t%d.png)](https://example.com/view/%d) | details |\n\n", i, i, i)
		}
		sb.WriteString("```go\nfunc sample() int { return 42 }\n```\n\n")
	}
	doc := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		imgs := Images(doc)
		if len(imgs) != 10 {
			b.Fatalf("got %d images, want 10", len(imgs))
		}
	}
}
