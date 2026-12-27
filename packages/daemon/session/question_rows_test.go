package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// askDemo starts a session whose turn asks a form with one question, and waits until it does.
func askDemo(t *testing.T, mgr *Manager) (sessionID string, q protocol.SessionQuestionRequest) {
	t.Helper()
	s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Please ask a question"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the question", func() bool {
		snap, _ := mgr.Get(s.ID)
		if len(snap.PendingQuestions) != 1 {
			return false
		}
		q = snap.PendingQuestions[0]
		return true
	})
	return s.ID, q
}

func questionRows(t *testing.T, mgr *Manager, sessionID string) (out []protocol.TimelineItem) {
	t.Helper()
	rows, _, _, err := mgr.store.FetchTimeline(sessionID, 0, 200, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineQuestion {
			out = append(out, r.Item)
		}
	}
	return out
}

func TestAnAnswerStaysInTheTranscript(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer protocol.QuestionAnswerRequest
		want   string
	}{
		"answered": {protocol.QuestionAnswerRequest{Approved: true, Answers: map[string]string{"Storage": "PostgreSQL"}}, "Which persistence backend should we target?\n→ PostgreSQL"},
		"declined": {protocol.QuestionAnswerRequest{Feedback: "not today"}, "Which persistence backend should we target?\n→ Declined: not today"},
	} {
		t.Run(name, func(t *testing.T) {
			mgr, _ := newTestManager(t)
			id, q := askDemo(t, mgr)
			if rows := questionRows(t, mgr, id); len(rows) != 1 || rows[0].Asked == nil || rows[0].Asked.Outcome != "" {
				t.Fatalf("the question that waits is not in the transcript: %+v", rows)
			}
			c.answer.SessionID, c.answer.QuestionID = id, q.ID
			if err := mgr.ResolveQuestion(c.answer); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := mgr.WaitForFinish(ctx, id); err != nil {
				t.Fatal(err)
			}
			rows := questionRows(t, mgr, id)
			if len(rows) != 1 || rows[0].Text != c.want || rows[0].Asked.Outcome != name {
				t.Fatalf("rows = %+v", rows)
			}
			if got := handoffEntryText(rows[0]); got != "[Asked the user] "+c.want {
				t.Errorf("another agent reads %q", got)
			}
		})
	}
}

func TestAStoppedTurnLeavesItsQuestionUnanswered(t *testing.T) {
	t.Parallel()
	mgr, _ := newTestManager(t)
	id, _ := askDemo(t, mgr)
	if err := mgr.Abort(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the question to be settled", func() bool {
		rows := questionRows(t, mgr, id)
		return len(rows) == 1 && rows[0].Asked.Outcome == protocol.QuestionOutcomeUnanswered
	})
}

// A question that a daemon restart left open is asked again with the same ID.
func TestAQuestionAskedAgainKeepsItsRow(t *testing.T) {
	mgr, st := newTestManager(t)
	snap, err := st.SaveSession(protocol.SessionSnapshot{ID: "s", Provider: "demo", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	q := protocol.SessionQuestionRequest{ID: "q1", SessionID: snap.ID, Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which one?"}}}
	first := &managerSink{mgr: mgr, la: &liveSession{snap: snap}, sessionID: snap.ID, turnID: "t1"}
	first.asked(q).left()
	rows, err := st.TurnRows(snap.ID, "t1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	next := &managerSink{mgr: mgr, la: &liveSession{snap: snap}, sessionID: snap.ID, turnID: "t1"}
	next.resume(rows)
	again := next.asked(q)
	if got := questionRows(t, mgr, snap.ID); len(got) != 1 || got[0].Asked.Outcome != "" {
		t.Fatalf("asked again: %+v", got)
	}
	again.answered(protocol.QuestionAnswerRequest{Approved: true, Answers: map[string]string{"Which one?": "that"}})
	if got := questionRows(t, mgr, snap.ID); len(got) != 1 || got[0].Text != "Which one?\n→ that" {
		t.Fatalf("answered: %+v", got)
	}
}
