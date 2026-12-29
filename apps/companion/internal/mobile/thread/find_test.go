//go:build !js

package thread

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFindReadsBackToAnOlderMessage looks for a word that only the start of the conversation has, two pages before what is loaded, and for one that none has.
func TestFindReadsBackToAnOlderMessage(t *testing.T) {
	s, host := startLive(t, nil, threadPage)
	row := func(seq int64, kind protocol.TimelineItemType, text string) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Epoch: 1, Sequence: seq, Item: protocol.TimelineItem{Type: kind, Text: text}}
	}
	pages := map[int64][]protocol.TimelineRow{
		0: {row(5, protocol.TimelineUserMessage, "Write a test"), row(6, protocol.TimelineAssistantMessage, "The test is there.")},
		5: {row(3, protocol.TimelineUserMessage, "Make it faster"), row(4, protocol.TimelineAssistantMessage, "It is faster now.")},
		3: {row(1, protocol.TimelineUserMessage, "Start with the lighthouse"), row(2, protocol.TimelineAssistantMessage, "Done.")},
	}
	host.answer(protocol.MsgFetchTimelineReq, func(raw json.RawMessage) any {
		var req protocol.FetchTimelineRequest
		if json.Unmarshal(raw, &req) != nil {
			return nil
		}
		var before int64
		if req.Direction == protocol.TimelineDirectionBefore && req.Cursor != nil {
			before = req.Cursor.Seq
		}
		rows := pages[before]
		if len(rows) == 0 {
			return nil
		}
		return protocol.FetchTimelineResponse{SessionID: "a", Epoch: 1, Direction: req.Direction, Rows: rows, HasOlder: rows[0].Sequence > 1,
			StartCursor: &protocol.TimelineCursor{Epoch: 1, Seq: rows[0].Sequence}, EndCursor: &protocol.TimelineCursor{Epoch: 1, Seq: rows[len(rows)-1].Sequence}}
	})
	// The history is read again only once its live rows are subscribed.
	host.answer(protocol.MsgTimelineSetSubscriptionReq, protocol.SetTimelineSubscriptionResponse{SubscriptionID: "sub", SessionIDs: []string{"a"}})
	s.state.RetryTimelineSync("a")
	s.WaitFor("text:Write a test", 5*time.Second)

	s.Post(func() { navigation.Of(s.state.Shell).FindInThread.Set(true) })
	s.WaitFor("id:thread-find-input", 3*time.Second)
	s.Type("id:thread-find-input", "lighthouse")
	s.WaitFor("text:1/1", 5*time.Second)
	if !s.Exists("text:Start with the lighthouse") {
		t.Fatal("the message is not in the conversation")
	}
	asked := host.count(protocol.MsgFetchTimelineReq)
	s.Clear("id:thread-find-input")
	s.Type("id:thread-find-input", "submarine")
	s.WaitFor("text:0/0", 3*time.Second)
	if got := host.count(protocol.MsgFetchTimelineReq); got != asked {
		t.Errorf("%d more pages were asked for before the start of the conversation", got-asked)
	}
}
