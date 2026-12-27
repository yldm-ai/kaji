//go:build !js

package session

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A question the session puts to the user gets a row in its transcript where it was asked, which then says what came back. The card the user answers goes with the answer, so without the row nobody could read later what was decided.

// askedRow is the row of a question that waits.
type askedRow struct {
	sink  *managerSink
	row   protocol.TimelineRow
	asked protocol.AskedQuestion
}

// asked writes the row of q, or takes up the one q got before a daemon restart. It is nil when the row could not be written.
func (s *managerSink) asked(q protocol.SessionQuestionRequest) *askedRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passOnTextLocked(true)
	a := &askedRow{sink: s, asked: protocol.NewAskedQuestion(q)}
	item := protocol.TimelineItem{Type: protocol.TimelineQuestion, ID: "question-" + q.ID, TurnID: s.turnID}
	if s.earlier != nil {
		rows, _ := s.mgr.store.TurnRows(s.sessionID, s.turnID)
		for _, row := range rows {
			if row.Item.Type == item.Type && row.Item.ID == item.ID {
				a.row = row
				a.saveLocked(a.asked)
				return a
			}
		}
	}
	s.fill(&item, a.asked)
	if s.turnCut() {
		settleOpenRow(&item)
	}
	row, err := s.mgr.store.AppendTimelineRow(s.sessionID, s.epoch, item)
	if err != nil {
		return nil
	}
	a.row = row
	s.updateLastSeq(row.Sequence)
	s.sendRow(row, row.Timestamp)
	return a
}

// answered writes what came back.
func (a *askedRow) answered(ans protocol.QuestionAnswerRequest) {
	if a == nil {
		return
	}
	a.sink.mu.Lock()
	defer a.sink.mu.Unlock()
	a.saveLocked(a.asked.WithAnswer(ans))
}

// left marks the row of a question whose turn ended, unless that has already been done or the row is gone.
func (a *askedRow) left() {
	if a == nil {
		return
	}
	s := a.sink
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, _ := s.mgr.store.TurnRows(s.sessionID, s.turnID)
	for _, row := range rows {
		if row.Sequence == a.row.Sequence && settleOpenRow(&row.Item) {
			a.row = row
			a.storeLocked()
			return
		}
	}
}

func (a *askedRow) saveLocked(asked protocol.AskedQuestion) {
	a.sink.fill(&a.row.Item, asked)
	a.storeLocked()
}

func (a *askedRow) storeLocked() {
	s := a.sink
	if s.mgr.store.UpdateTimelineRow(a.row) != nil {
		return
	}
	s.mgr.invalidateTimelineView(s.sessionID)
	s.sendRow(a.row, time.Now().UTC())
}

// fill sets what item says about asked, with the workspace's secrets masked.
func (s *managerSink) fill(item *protocol.TimelineItem, asked protocol.AskedQuestion) {
	asked.Title, asked.Notes = s.red.Redact(asked.Title), s.red.Redact(asked.Notes)
	items := make([]protocol.AskedItem, len(asked.Items))
	for i, q := range asked.Items {
		q.Header, q.Question, q.Answer = s.red.Redact(q.Header), s.red.Redact(q.Question), s.red.Redact(q.Answer)
		options := make([]string, len(q.Options))
		for j, o := range q.Options {
			options[j] = s.red.Redact(o)
		}
		q.Options = options
		items[i] = q
	}
	asked.Items = items
	item.Asked, item.Text = &asked, asked.String()
}

func (s *managerSink) sendRow(row protocol.TimelineRow, at time.Time) {
	s.mgr.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: s.sessionID, TurnID: s.turnID, Row: &row, Timestamp: at})
}
