package chatview

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTurnPages gathers what the tool calls of one turn opened, whatever the reply says.
func TestTurnPages(t *testing.T) {
	rows := []protocol.TimelineRow{{Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "before"}}}
	add := func(turn string, it protocol.TimelineItem) {
		it.TurnID = turn
		rows = append(rows, protocol.TimelineRow{Item: it})
	}
	fetch := func(url string, status protocol.ToolCallStatus) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "WebFetch", ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: url}}
	}
	browse := func(tool, url string) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: tool, ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"url": url}}}
	}
	reply := func(took int64) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "See https://never.example/opened", TurnDurationMs: took}
	}
	add("a", fetch("https://older.example/", protocol.ToolCallCompleted))
	add("a", reply(5))
	add("b", protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "question"})
	add("b", fetch("https://go.dev/doc?x=1#top", protocol.ToolCallCompleted))
	add("b", fetch("https://failed.example/", protocol.ToolCallFailed))
	add("b", fetch("latest go release", protocol.ToolCallCompleted))
	add("b", fetch("file:///etc/hosts", protocol.ToolCallCompleted))
	add("b", browse("mcp__kaji__browser_new_tab", "https://user:secret@example.com/a"))
	add("b", browse("mcp__kaji__browser_navigate", "http://localhost:3000/"))
	add("b", browse("mcp__kaji__browser_navigate", "http://127.0.0.1:3000/"))
	add("b", browse("mcp__other__upload", "https://elsewhere.example/"))
	add("b", reply(0))
	add("b", fetch("https://go.dev/doc?x=1#more", protocol.ToolCallCompleted))
	add("b", fetch("http://docs.example/", protocol.ToolCallCompleted))
	add("b", reply(7))
	add("c", protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "next"})
	add("c", reply(3))
	for i := range rows {
		rows[i].Sequence = int64(i + 1)
	}
	var got [][]string
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineAssistantMessage {
			got = append(got, TurnPages(rows, r.Sequence))
		}
	}
	want := [][]string{{"https://older.example/"}, nil, {"https://go.dev/doc?x=1", "https://example.com/a", "http://docs.example/"}, nil}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Fatalf("the pages are %q, want %q", got, want)
	}
	if p := TurnPages(rows, 999); p != nil {
		t.Fatalf("a reply that is not there read %q", p)
	}
}
