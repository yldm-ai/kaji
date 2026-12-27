package state

import (
	"maps"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTypedAnswersGoUnderTheirQuestions(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	q := protocol.SessionQuestionRequest{ID: "q1", SessionID: "se-1", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
		{Question: "What is it called?", MultiSelect: true},
	}}
	for _, text := range []string{"s", "sh", "shop"} {
		s.SetQuestionAnswer(q, 1, text)
	}
	s.SubmitQuestion(q)
	if len(d.requests) > 0 {
		t.Fatal("the form was sent although nobody chose a database")
	}
	s.PickQuestionOption(q, 0, "PostgreSQL")
	s.SubmitQuestion(q)
	var req protocol.QuestionAnswerRequest
	d.next(t, &req)
	if want := map[string]string{"Database": "PostgreSQL", "What is it called?": "shop"}; !maps.Equal(req.Answers, want) {
		t.Fatalf("answers = %v, want %v", req.Answers, want)
	}
}

func TestNotesAloneAnswerAForm(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	q := protocol.SessionQuestionRequest{ID: "q1", SessionID: "se-1", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
		{Header: "Port", Options: []protocol.SessionQuestionOption{{Label: "80"}, {Label: "8080"}}},
	}}
	card := SlotCard{Kind: SlotQuestion, Question: q}
	ready := func() bool { return core.Untracked(s.Scope, func() bool { return s.CardOffers(card, "approve") }) }
	if ready() {
		t.Fatal("an empty form can be sent")
	}

	// The pick of the last question sends nothing while the first has no answer, and the digit keys go there. A second press takes a pick back.
	s.ToggleQuestionOption(q, 0, "SQLite")
	s.ToggleQuestionOption(q, 0, "SQLite")
	s.ToggleQuestionOption(q, 1, "80")
	s.SubmitQuestion(q)
	if a := s.QuestionAnswers.GetUntracked()["q1"]; len(d.requests) > 0 || a.Active != 0 || !maps.Equal(a.Picked, map[string]string{"Port": "80"}) {
		t.Fatalf("after a pick of the last question alone: %d requests, %+v", len(d.requests), a)
	}
	s.ToggleQuestionOption(q, 1, "80")

	s.SetQuestionNotes(q, "Neither, use the one we have")
	if !ready() {
		t.Fatal("an answer in the user's own words cannot be sent")
	}
	s.SubmitQuestion(q)
	var req protocol.QuestionAnswerRequest
	d.next(t, &req)
	if want := map[string]string{protocol.QuestionNotes: "Neither, use the one we have"}; !maps.Equal(req.Answers, want) {
		t.Fatalf("answers = %v, want the words alone", req.Answers)
	}
}

// A refusal carries the words that were typed as its reason, and nothing that was picked before.
func TestDecliningAFormSendsNoAnswer(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer(nil), nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap(nil), nil)
	q := protocol.SessionQuestionRequest{ID: "q1", SessionID: "se-1", Questions: []protocol.SessionQuestionItem{{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}}}}}
	s.PickQuestionOption(q, 0, "SQLite")
	s.SetQuestionNotes(q, " Not before Monday ")
	s.DeclineQuestion(q)
	var req protocol.QuestionAnswerRequest
	d.next(t, &req)
	if !req.Declined() || req.Feedback != "Not before Monday" {
		t.Fatalf("request = %+v", req)
	}
}
