package state

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A conversation is exported whole also while the chat has none of it yet.
func TestAConversationIsExportedBeforeItIsLoaded(t *testing.T) {
	s, d, q := newResendTest(t)
	rows := s.TimelineSignal("se-1").GetUntracked()
	s.TimelineSignal("se-1").Set(nil)

	var got string
	done := false
	s.ExportActiveConversation(func(md string) { got, done = md, true })
	if done {
		t.Fatalf("exports %q before the conversation is there", got)
	}
	var page protocol.FetchTimelineRequest
	sm := d.request(t, protocol.MsgFetchTimelineReq, &page)
	if page.SessionID != "se-1" || page.Direction != protocol.TimelineDirectionTail || page.Cursor != nil {
		t.Fatalf("asks for %+v", page)
	}
	d.answerWith(sm, protocol.FetchTimelineResponse{Rows: rows[2:], HasOlder: true, StartCursor: &protocol.TimelineCursor{Epoch: 1, Seq: 3}})
	sm = d.request(t, protocol.MsgFetchTimelineReq, &page)
	if page.Direction != protocol.TimelineDirectionBefore || page.Cursor == nil || page.Cursor.Seq != 3 {
		t.Fatalf("goes on with %+v", page)
	}
	d.answerWith(sm, protocol.FetchTimelineResponse{Rows: rows[:2]})
	q.drainUntil(t, "the export", func() bool { return done })
	last := -1
	for _, text := range []string{"first", "one", "second", "two"} {
		at := strings.Index(got, text)
		if at <= last {
			t.Fatalf("%q is missing or out of order in %q", text, got)
		}
		last = at
	}
	if len(s.TimelineSignal("se-1").GetUntracked()) != 0 {
		t.Error("the export filled the chat")
	}
}

// A saved conversation holds what was asked for, and no access key.
func TestConversationFile(t *testing.T) {
	key := "ghp_" + strings.Repeat("a1B2", 9)
	snap := protocol.SessionSnapshot{ID: "se-1", Title: "Keys", Provider: "claude"}
	rows := []protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Use " + key}},
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "Think"}},
		{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Command: "env", Output: "A=1\n" + key}}},
	}
	for kind, holds := range map[ConversationFile][3]bool{ConversationMessages: {true, false, false}, ConversationWhole: {true, true, true}, ConversationJSON: {true, true, true}} {
		data, err := conversationFile(snap, rows, kind)
		if err != nil {
			t.Fatal(err)
		}
		for i, text := range []string{"Use [REDACTED:ACCESS_KEY]", "Think", "A=1"} {
			if strings.Contains(string(data), text) != holds[i] {
				t.Errorf("kind %d, %q: %s", kind, text, data)
			}
		}
		if strings.Contains(string(data), key) {
			t.Errorf("kind %d holds the key", kind)
		}
		if kind == ConversationJSON {
			var back protocol.ExportedConversation
			if err := json.Unmarshal(data, &back); err != nil || len(back.Rows) != 3 || back.Rows[2].Item.Detail.Output != "A=1\n[REDACTED:ACCESS_KEY]" {
				t.Errorf("JSON: %+v, %v", back, err)
			}
		}
	}
	if got := conversationFileName("Keys", ConversationJSON); got != "Keys.json" {
		t.Error(got)
	}
}
