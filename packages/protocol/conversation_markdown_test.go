package protocol

import (
	"strings"
	"testing"
)

func TestConversationMarkdownFull(t *testing.T) {
	session := SessionSnapshot{Title: "Totals", Provider: "claude"}
	rows := []TimelineRow{
		{Item: TimelineItem{Type: TimelineUserMessage, Text: "Fix the total"}},
		{Item: TimelineItem{Type: TimelineReasoning, Text: "The sum is off.\nLook at rounding."}},
		{Item: TimelineItem{Type: TimelineToolCall, ToolName: "Bash", ToolStatus: ToolCallCompleted, Detail: &ToolCallDetail{Command: "go test ./...", Output: "ok\n```\nfence\n```\n"}}},
		{Item: TimelineItem{Type: TimelineToolCall, ToolName: "Edit", ToolStatus: ToolCallCompleted, Detail: &ToolCallDetail{FilePath: "total.go", OldString: "a\nb\n", NewString: "c"}}},
		{Item: TimelineItem{Type: TimelineToolCall, ToolName: "ask", ToolStatus: ToolCallFailed, Detail: &ToolCallDetail{RawInput: map[string]any{"depth": 2}}}},
		{Item: TimelineItem{Type: TimelineAssistantMessage, Text: "Done."}},
	}
	want := "# Totals (claude)\n\n## User\n\nFix the total\n\n## Thinking\n\n> The sum is off.\n> Look at rounding.\n\n" +
		"> Tool `Bash` (completed)\n\n```sh\ngo test ./...\n```\n\n````\nok\n```\nfence\n```\n````\n\n" +
		"> Tool `Edit` (completed)\n\nFile: total.go\n\n```diff\n-a\n-b\n+c\n```\n\n" +
		"> Tool `ask` (failed)\n\n```json\n{\n  \"depth\": 2\n}\n```\n\n## Assistant\n\nDone.\n\n"
	if got := ConversationMarkdownFull(session, rows); got != want {
		t.Errorf("full:\n%s\nwant:\n%s", got, want)
	}
	if got := ConversationMarkdown(session, rows); strings.Contains(got, "rounding") || strings.Contains(got, "go test") || !strings.Contains(got, "> Tool `Edit` (completed)\n\n> Tool `ask`") {
		t.Errorf("short:\n%s", got)
	}
}

// A gap in the conversation shows in both forms, unlike the other notices.
func TestConversationMarkdownShowsDamagedEntries(t *testing.T) {
	rows := []TimelineRow{
		{Item: TimelineItem{Type: TimelineUserMessage, Text: "Fix the total"}},
		{Item: TimelineItem{Type: TimelineNotification, Severity: "warning", Text: TimelineDamagedText}},
		{Item: TimelineItem{Type: TimelineNotification, Severity: "warning", Text: "The limit is near"}},
		{Item: TimelineItem{Type: TimelineAssistantMessage, Text: "Done."}},
	}
	want := "# Totals (claude)\n\n## User\n\nFix the total\n\n> This entry is damaged and cannot be read.\n\n## Assistant\n\nDone.\n\n"
	if got := ConversationMarkdown(SessionSnapshot{Title: "Totals", Provider: "claude"}, rows); got != want {
		t.Errorf("short:\n%s\nwant:\n%s", got, want)
	}
	if got := ConversationMarkdownFull(SessionSnapshot{}, rows); !strings.Contains(got, "> "+TimelineDamagedText+"\n\n> The limit is near\n") {
		t.Errorf("full:\n%s", got)
	}
}

func TestConversationMarkdownNamesWhatWasAttached(t *testing.T) {
	rows := []TimelineRow{
		{Item: TimelineItem{Type: TimelineUserMessage, Text: "Look", Attachments: []SessionAttachment{{Type: "image", Name: "wide\nroom.png"}, {Type: "file", Path: "notes/plan.md"}}}},
		{Item: TimelineItem{Type: TimelineUserMessage, Attachments: []SessionAttachment{{Type: "file", Name: "a.txt"}}}},
	}
	want := "# S (demo)\n\n## User\n\nLook\n\n> Attached: wide room.png\n\n> Attached: notes/plan.md\n\n## User\n\n> Attached: a.txt\n\n"
	if got := ConversationMarkdown(SessionSnapshot{Title: "S", Provider: "demo"}, rows); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}
