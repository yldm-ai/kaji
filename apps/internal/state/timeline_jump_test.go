package state

import (
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A jump reads as many pages as it takes to reach the message, and says so when the message is gone.
func TestJumpReadsBackToTheMessage(t *testing.T) {
	jump := func(t *testing.T, target int64, pages ...[]protocol.TimelineRow) (revealed int64, toasts int) {
		t.Helper()
		s, d, q := newPromptTestState(t)
		s.tsync, s.timelines = newTimelineSync(), map[string]*core.Signal[[]protocol.TimelineRow]{}
		s.tsync.windows["se-1"] = &timelineWindow{epoch: 1, endSeq: 12}
		s.TimelineSignal("se-1").Set(seqRows(11, 12))
		view := s.TimelineView("se-1")
		view.Loaded.Set(true)
		view.HasOlder.Set(len(pages) > 0)
		count := countToasts(s)
		s.JumpToTimelinePrompt("se-1", target)
		for i, rows := range pages {
			var asked protocol.FetchTimelineRequest
			req := d.next(t, &asked)
			held := s.TimelineSignal("se-1").GetUntracked()
			if asked.Direction != protocol.TimelineDirectionBefore || asked.Cursor.Seq != held[0].Sequence {
				t.Fatalf("page %d: asked %+v of %d rows from %d", i, asked, len(held), held[0].Sequence)
			}
			d.answerWith(req, protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1, Rows: rows, HasOlder: i < len(pages)-1})
			q.drainUntil(t, "the page", func() bool { return len(s.TimelineSignal("se-1").GetUntracked()) == len(held)+len(rows) })
		}
		q.drain()
		if view.LoadingOlder.GetUntracked() {
			t.Fatal("still reading")
		}
		return view.RevealSeq.GetUntracked(), count()
	}
	for _, c := range []struct {
		name     string
		target   int64
		pages    [][]protocol.TimelineRow
		revealed int64
		toasts   int
	}{
		{name: "on screen", target: 11, revealed: 11},
		{name: "one page back", target: 6, pages: [][]protocol.TimelineRow{seqRows(5, 6, 10)}, revealed: 6},
		{name: "several pages back", target: 3, pages: [][]protocol.TimelineRow{seqRows(9, 10), seqRows(6, 8), seqRows(2, 3)}, revealed: 3},
		{name: "taken back meanwhile", target: 7, pages: [][]protocol.TimelineRow{seqRows(9, 10), seqRows(6, 8)}, toasts: 1},
		{name: "before the first message", target: 1, pages: [][]protocol.TimelineRow{seqRows(9, 10)}, toasts: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if revealed, toasts := jump(t, c.target, c.pages...); revealed != c.revealed || toasts != c.toasts {
				t.Errorf("revealed %d with %d notices, want %d with %d", revealed, toasts, c.revealed, c.toasts)
			}
		})
	}
}

// A jump to a message of a chat that was never opened, as from the search, waits for the chat's latest turns and goes on from there.
func TestJumpWaitsForTheFirstPage(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.tsync, s.timelines = newTimelineSync(), map[string]*core.Signal[[]protocol.TimelineRow]{}
	s.JumpToTimelinePrompt("se-1", 6)
	s.installTimelineTail(s.Client(), "se-1", protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1, Rows: seqRows(11, 12), HasOlder: true, EndCursor: &protocol.TimelineCursor{Epoch: 1, Seq: 12}})
	var asked protocol.FetchTimelineRequest
	req := d.next(t, &asked)
	if asked.Direction != protocol.TimelineDirectionBefore || asked.Cursor == nil || asked.Cursor.Seq != 11 {
		t.Fatalf("asked %+v", asked)
	}
	d.answerWith(req, protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1, Rows: seqRows(5, 6, 10)})
	q.drainUntil(t, "the message", func() bool { return s.TimelineView("se-1").RevealSeq.GetUntracked() == 6 })
}

// Opening a match selects the workspace and then the chat, which asks for the latest turns twice. The later answer must not take away the history the jump has read back to its message.
func TestJumpSurvivesASecondFirstPage(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.tsync, s.timelines = newTimelineSync(), map[string]*core.Signal[[]protocol.TimelineRow]{}
	tail := protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1, Rows: seqRows(11, 12), HasOlder: true, EndCursor: &protocol.TimelineCursor{Epoch: 1, Seq: 12}}
	var first, second, asked protocol.FetchTimelineRequest
	go s.loadTimelineTail(s.Client(), "se-1")
	early := d.next(t, &first)
	go s.loadTimelineTail(s.Client(), "se-1")
	late := d.next(t, &second)
	s.JumpToTimelinePrompt("se-1", 6)
	d.answerWith(early, tail)
	q.drainUntil(t, "the latest turns", func() bool { return s.TimelineView("se-1").LoadingOlder.GetUntracked() })
	d.answerWith(d.next(t, &asked), protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1, Rows: seqRows(5, 6, 10)})
	q.drainUntil(t, "the message", func() bool { return s.TimelineView("se-1").RevealSeq.GetUntracked() == 6 })
	d.answerWith(late, tail)
	// The chat only asks for what is newer than its rows.
	var after protocol.FetchTimelineRequest
	req := make(chan protocol.SessionMessage, 1)
	go func() { req <- <-d.requests }()
	var sm protocol.SessionMessage
	q.drainUntil(t, "the question for newer rows", func() bool {
		select {
		case sm = <-req:
			return true
		default:
			return false
		}
	})
	if err := json.Unmarshal(sm.Data, &after); err != nil {
		t.Fatal(err)
	}
	if after.Direction != protocol.TimelineDirectionAfter || after.Cursor == nil || after.Cursor.Seq != 12 {
		t.Fatalf("asked %+v", after)
	}
	if rows := s.TimelineSignal("se-1").GetUntracked(); len(rows) != 5 {
		t.Fatalf("the chat holds %d rows, want the 5 it had read", len(rows))
	}
	d.answerWith(sm, protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1})
}
