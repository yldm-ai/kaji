package state

import (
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
