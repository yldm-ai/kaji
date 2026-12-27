package protocol

import "testing"

func TestAskedQuestionSaysWhatCameBack(t *testing.T) {
	form := NewAskedQuestion(SessionQuestionRequest{ID: "q", Kind: "question", Title: "Setup", Questions: []SessionQuestionItem{
		{Header: "Store", Question: "Which database?", Options: []SessionQuestionOption{{Label: "SQLite"}, {Label: "Postgres"}}},
		{Header: "Extras", Question: "Anything else?", MultiSelect: true},
	}})
	token := NewAskedQuestion(SessionQuestionRequest{ID: "t", Kind: "question", Questions: []SessionQuestionItem{{Question: "Which token?", Secret: true}}})
	plan := NewAskedQuestion(SessionQuestionRequest{ID: "p", Kind: "plan", Title: "Move the store"})
	for name, c := range map[string]struct {
		asked   AskedQuestion
		outcome string
		text    string
	}{
		"waiting": {form, "", "Which database?\nAnything else?"},
		"answered": {form.WithAnswer(QuestionAnswerRequest{Approved: true, Answers: map[string]string{"Store": "SQLite", QuestionNotes: "in memory"}}), QuestionOutcomeAnswered,
			"Which database?\n→ SQLite\nAnything else?\n→ in memory"},
		"answered without the flag": {form.WithAnswer(QuestionAnswerRequest{Answers: map[string]string{"Store": "SQLite"}}), QuestionOutcomeAnswered,
			"Which database?\n→ SQLite\nAnything else?"},
		"secret": {token.WithAnswer(QuestionAnswerRequest{Approved: true, Answers: map[string]string{"Which token?": "hunter2", QuestionNotes: "it is hunter2"}}), QuestionOutcomeAnswered,
			"Which token?\n→ (kept secret)"},
		"declined":      {form.WithAnswer(QuestionAnswerRequest{Feedback: "later"}), QuestionOutcomeDeclined, "Which database?\nAnything else?\n→ Declined: later"},
		"plan approved": {plan.WithAnswer(QuestionAnswerRequest{Approved: true}), QuestionOutcomeApproved, "Move the store\n→ Approved"},
		"plan revised":  {plan.WithAnswer(QuestionAnswerRequest{Feedback: "smaller steps"}), QuestionOutcomeDeclined, "Move the store\n→ Declined: smaller steps"},
	} {
		if c.asked.Outcome != c.outcome || c.asked.String() != c.text {
			t.Errorf("%s: %q\n%s", name, c.asked.Outcome, c.asked)
		}
		for _, item := range c.asked.Items {
			if item.Secret && item.Answer != "" {
				t.Errorf("%s: the secret answer %q is kept", name, item.Answer)
			}
		}
	}
	if form.Items[0].Answer != "" || form.Outcome != "" {
		t.Errorf("an answer changed the question that waits: %+v", form)
	}
}
