package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Find asks the host for the older message that holds its text, and does not ask again once there is none.
func TestFindReadsBackToTheText(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer protocol.FetchTimelineResponse
		held   int
		older  bool
		none   bool
	}{
		{name: "found", answer: protocol.FetchTimelineResponse{Rows: seqRows(4, 5, 6), FoundSequence: 4, HasOlder: true}, held: 5, older: true},
		{name: "found further back than the page goes", answer: protocol.FetchTimelineResponse{Rows: seqRows(9, 10), FoundSequence: 4, HasOlder: true}, held: 4, older: true},
		{name: "in no older message", answer: protocol.FetchTimelineResponse{HasOlder: true}, held: 2, older: true, none: true},
		{name: "on a host that does not know Find", answer: protocol.FetchTimelineResponse{Rows: seqRows(9, 10), HasOlder: true}, held: 4, older: true},
		{name: "in the page of such a host", answer: protocol.FetchTimelineResponse{Rows: []protocol.TimelineRow{{Sequence: 9, Item: protocol.TimelineItem{Text: "Trains to Kyoto"}}, {Sequence: 10}}, HasOlder: true}, held: 4, older: true, none: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			s.tsync, s.timelines = newTimelineSync(), map[string]*core.Signal[[]protocol.TimelineRow]{}
			s.tsync.windows["se-1"] = &timelineWindow{epoch: 1, endSeq: 12}
			s.TimelineSignal("se-1").Set(seqRows(11, 12))
			view := s.TimelineView("se-1")
			view.HasOlder.Set(true)
			s.FindInOlderTurns("se-1", "kyoto")
			var asked protocol.FetchTimelineRequest
			req := d.next(t, &asked)
			if asked.Find != "kyoto" || asked.Direction != protocol.TimelineDirectionBefore || asked.Cursor == nil || asked.Cursor.Seq != 11 || !asked.WholeTurns {
				t.Fatalf("asked %+v", asked)
			}
			c.answer.SessionID, c.answer.Epoch = "se-1", 1
			d.answerWith(req, c.answer)
			q.drainUntil(t, "the page", func() bool { return !view.LoadingOlder.GetUntracked() })
			if n := len(s.TimelineSignal("se-1").GetUntracked()); n != c.held || view.HasOlder.GetUntracked() != c.older || (view.NotInOlder.GetUntracked() == "kyoto") != c.none {
				t.Errorf("%d rows, older %v, not in older %q", n, view.HasOlder.GetUntracked(), view.NotInOlder.GetUntracked())
			}
		})
	}
}
