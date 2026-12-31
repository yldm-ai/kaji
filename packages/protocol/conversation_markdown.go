package protocol

import (
	"cmp"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

// ConversationMarkdown formats a session's timeline rows into Markdown, or "" when there are none. Of the notices between the messages it has only those that stand for an entry that cannot be read, so that the gap shows.
func ConversationMarkdown(session SessionSnapshot, rows []TimelineRow) string {
	return conversationMarkdown(session, rows, false)
}

// ConversationMarkdownFull is ConversationMarkdown with the thinking, what tools were given and what they returned, and what else the timeline says, such as errors.
func ConversationMarkdownFull(session SessionSnapshot, rows []TimelineRow) string {
	return conversationMarkdown(session, rows, true)
}

func conversationMarkdown(session SessionSnapshot, rows []TimelineRow, full bool) string {
	if len(rows) == 0 {
		return ""
	}
	est := len(session.Title) + len(session.Provider) + 8
	for i := range rows {
		it := &rows[i].Item
		switch it.Type {
		case TimelineUserMessage:
			est += len("## User\n\n\n\n") + len(it.Text)
		case TimelineAssistantMessage:
			est += len("## Assistant\n\n\n\n") + len(it.Text)
		case TimelineToolCall:
			est += len("> Tool `` ()\n\n") + len(it.ToolName) + len(it.ToolStatus)
		}
	}
	var b strings.Builder
	b.Grow(est)
	b.WriteString("# ")
	b.WriteString(session.Title)
	b.WriteString(" (")
	b.WriteString(session.Provider)
	b.WriteString(")\n\n")
	for i := range rows {
		it := &rows[i].Item
		switch it.Type {
		case TimelineUserMessage:
			b.WriteString("## User\n\n")
			if it.Text != "" || len(it.Attachments) == 0 {
				b.WriteString(it.Text)
				b.WriteString("\n\n")
			}
			for i := range it.Attachments {
				a := &it.Attachments[i]
				b.WriteString("> Attached: ")
				b.WriteString(strings.Join(strings.Fields(cmp.Or(a.Name, a.Path, a.Type)), " "))
				b.WriteString("\n\n")
			}
		case TimelineAssistantMessage:
			b.WriteString("## Assistant\n\n")
			b.WriteString(it.Text)
			b.WriteString("\n\n")
		case TimelineToolCall:
			b.WriteString("> Tool `")
			b.WriteString(it.ToolName)
			b.WriteString("` (")
			b.WriteString(string(it.ToolStatus))
			b.WriteString(")\n\n")
			if full && it.Detail != nil {
				writeToolDetail(&b, it.Detail)
			}
		case TimelineReasoning:
			if full && strings.TrimSpace(it.Text) != "" {
				b.WriteString("## Thinking\n\n")
				writeQuoted(&b, strings.TrimSpace(it.Text))
				b.WriteByte('\n')
			}
		default:
			if (full || it.Text == TimelineDamagedText) && strings.TrimSpace(it.Text) != "" {
				writeQuoted(&b, strings.TrimSpace(it.Text))
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// writeToolDetail writes what a tool was given and what it returned.
func writeToolDetail(b *strings.Builder, d *ToolCallDetail) {
	line := func(name, value string) {
		if value != "" {
			b.WriteString(name)
			b.WriteString(": ")
			b.WriteString(strings.Join(strings.Fields(value), " "))
			b.WriteString("\n\n")
		}
	}
	line("File", d.FilePath)
	line("Search", d.Query)
	line("Address", d.URL)
	line("Task", d.Description)
	writeFenced(b, "sh", d.Command)
	if d.OldString != "" || d.NewString != "" {
		var diff strings.Builder
		for _, part := range []struct{ sign, text string }{{"-", d.OldString}, {"+", d.NewString}} {
			if part.text != "" {
				diff.WriteString(part.sign + strings.ReplaceAll(strings.TrimSuffix(part.text, "\n"), "\n", "\n"+part.sign) + "\n")
			}
		}
		writeFenced(b, "diff", diff.String())
	}
	if d.Command == "" && d.FilePath == "" && d.Query == "" && d.URL == "" && d.Description == "" && len(d.RawInput) > 0 {
		if data, err := jsonv2.Marshal(d.RawInput, protoJSONMarshalOpts, jsontext.WithIndent("  ")); err == nil {
			writeFenced(b, "json", string(data))
		}
	}
	writeFenced(b, "", d.Content)
	writeFenced(b, "", d.Output)
}

// writeFenced writes text as a code block whose fence is longer than any in it.
func writeFenced(b *strings.Builder, language, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	b.WriteString(fence)
	b.WriteString(language)
	b.WriteString("\n")
	b.WriteString(strings.TrimRight(text, "\n"))
	b.WriteString("\n")
	b.WriteString(fence)
	b.WriteString("\n\n")
}

// ExportedConversation is a whole conversation as JSON has it.
type ExportedConversation struct {
	Session SessionSnapshot `json:"session"`
	Rows    []TimelineRow   `json:"rows"`
}
