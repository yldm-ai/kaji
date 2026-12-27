//go:build !js

package sessioncmd

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkTimelineWriterRememberRows_500_Text(b *testing.B) {
	rows := makeRichBenchmarkTimelineRows(500)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tw := newTimelineWriter(io.Discard, "", false, false)
		tw.rememberRows(rows)
	}
}

func BenchmarkTimelineWriterRememberRows_500_JSON(b *testing.B) {
	rows := makeRichBenchmarkTimelineRows(500)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tw := newTimelineWriter(io.Discard, "", true, false)
		tw.rememberRows(rows)
	}
}

func TestPass8TimelineWriterRememberAndStreamParity(t *testing.T) {
	history := []protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Hello"}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Part 1"}},
		{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "bash", ToolStatus: protocol.ToolCallRunning}},
		{Sequence: 4, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "Thinking"}},
	}

	for _, jsonMode := range []bool{false, true} {
		var buf bytes.Buffer
		tw := newTimelineWriter(&buf, "", jsonMode, false)
		tw.rememberRows(history)

		// Re-sending remembered user message with a checkpoint must not re-print.
		tw.handle(protocol.SessionStreamEvent{
			Type: protocol.StreamTimeline,
			Row: &protocol.TimelineRow{
				Sequence: 1,
				Item:     protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Hello", CheckpointRef: "cp-1"},
			},
		})
		// Re-sending final snapshot of remembered assistant message must not re-print.
		tw.handle(protocol.SessionStreamEvent{
			Type: protocol.StreamTimeline,
			Row: &protocol.TimelineRow{
				Sequence: 2,
				Item:     protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Part 1"},
			},
		})
		// Re-sending same tool status must not re-print.
		tw.handle(protocol.SessionStreamEvent{
			Type: protocol.StreamTimeline,
			Row: &protocol.TimelineRow{
				Sequence: 3,
				Item:     protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "bash", ToolStatus: protocol.ToolCallRunning},
			},
		})
		if buf.Len() != 0 {
			t.Fatalf("json=%v: unexpected output for remembered rows: %q", jsonMode, buf.String())
		}

		// Tool status transition MUST print once.
		tw.handle(protocol.SessionStreamEvent{
			Type: protocol.StreamTimeline,
			Row: &protocol.TimelineRow{
				Sequence: 3,
				Item:     protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "bash", ToolStatus: protocol.ToolCallCompleted},
			},
		})
		if !strings.Contains(buf.String(), "completed") {
			t.Fatalf("json=%v: expected completed tool output, got %q", jsonMode, buf.String())
		}

		// Streaming deltas on a new sequence (and also sequence 0 edge case).
		buf.Reset()
		tw.handle(protocol.SessionStreamEvent{
			Type:  protocol.StreamTimeline,
			Delta: "foo",
			Row: &protocol.TimelineRow{
				Sequence: 5,
				Item:     protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "foo", Streaming: true},
			},
		})
		tw.handle(protocol.SessionStreamEvent{
			Type:  protocol.StreamTimeline,
			Delta: "bar",
			Row: &protocol.TimelineRow{
				Sequence: 5,
				Item:     protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "foobar", Streaming: true},
			},
		})
		// Final snapshot after streaming must close chain and not duplicate text.
		tw.handle(protocol.SessionStreamEvent{
			Type: protocol.StreamTimeline,
			Row: &protocol.TimelineRow{
				Sequence: 5,
				Item:     protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "foobar"},
			},
		})
		got := buf.String()
		if !jsonMode && got != "foobar\n" {
			t.Fatalf("text streaming got %q, want %q", got, "foobar\n")
		}
		if jsonMode && strings.Count(got, "\n") != 2 {
			t.Fatalf("json streaming expected 2 lines, got %q", got)
		}
	}
}
