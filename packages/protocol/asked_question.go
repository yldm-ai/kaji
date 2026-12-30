package protocol

import (
	"cmp"
	"strings"
)

const (
	MsgSessionQuestionAnswerReq  = "session.question.answer.request"
	MsgSessionQuestionAnswerResp = "session.question.answer.response"
)

// AskedQuestion is what a session asked the user and what came back, on a TimelineQuestion row. The row stands where the session asked and gets its Outcome with the answer.
type AskedQuestion struct {
	// ID is that of the SessionQuestionRequest.
	ID    string `json:"id"`
	Kind  string `json:"kind"` // "question" | "plan"
	Title string `json:"title,omitempty"`
	// Outcome is one of the QuestionOutcome constants, "" while the session waits for the answer.
	Outcome string      `json:"outcome,omitempty"`
	Items   []AskedItem `json:"items,omitempty"`
	// Notes are the words given beside the answers, with an approval or as the reason of a refusal.
	Notes string `json:"notes,omitempty"`
}

// Outcomes of an AskedQuestion.
const (
	QuestionOutcomeAnswered   = "answered"
	QuestionOutcomeDeclined   = "declined"   // no answer, or the plan goes back
	QuestionOutcomeApproved   = "approved"   // a plan
	QuestionOutcomeUnanswered = "unanswered" // its turn ended before an answer came
)

// AskedItem is one question of an AskedQuestion.
type AskedItem struct {
	Header   string `json:"header,omitempty"`
	Question string `json:"question"`
	// Options are the labels of the choices there were.
	Options []string `json:"options,omitempty"`
	// Answer is empty when the question was left out, and for a Secret one, whose answer is never kept.
	Answer string `json:"answer,omitempty"`
	Secret bool   `json:"secret,omitempty"`
}

// NewAskedQuestion is q as it stands in the timeline while it waits.
func NewAskedQuestion(q SessionQuestionRequest) AskedQuestion {
	out := AskedQuestion{ID: q.ID, Kind: q.Kind, Title: q.Title}
	for _, item := range q.Questions {
		asked := AskedItem{Header: item.Header, Question: item.Question, Secret: item.Secret}
		for _, o := range item.Options {
			asked.Options = append(asked.Options, o.Label)
		}
		out.Items = append(out.Items, asked)
	}
	return out
}

// WithAnswer is q once a answered it.
func (q AskedQuestion) WithAnswer(a QuestionAnswerRequest) AskedQuestion {
	plan := q.Kind == "plan"
	switch {
	case plan && a.Approved:
		q.Outcome = QuestionOutcomeApproved
	case plan || a.Declined():
		q.Outcome = QuestionOutcomeDeclined
	default:
		q.Outcome = QuestionOutcomeAnswered
	}
	q.Notes = strings.TrimSpace(a.Feedback)
	items := make([]AskedItem, len(q.Items))
	noted, secret := false, false
	for i, item := range q.Items {
		key := cmp.Or(item.Header, item.Question)
		noted, secret = noted || key == QuestionNotes, secret || item.Secret
		if !item.Secret {
			item.Answer = strings.TrimSpace(cmp.Or(a.Answers[key], a.Answers[item.Question]))
			if item.Answer != "" && item.Answer == q.Notes {
				q.Notes = ""
			}
		}
		items[i] = item
	}
	q.Items = items
	if secret && q.Outcome == QuestionOutcomeAnswered {
		// Words beside a question may be its answer.
		q.Notes = ""
		return q
	}
	if notes := strings.TrimSpace(a.Answers[QuestionNotes]); notes != "" && !noted {
		q.Notes = notes
	}
	return q
}

// String is q in English, a line for each question and each answer. It is the Text of its row, for what does not know the type.
func (q AskedQuestion) String() string {
	var lines []string
	if len(q.Items) == 0 && q.Title != "" {
		lines = append(lines, q.Title)
	}
	for _, item := range q.Items {
		lines = append(lines, item.Question)
		switch {
		case q.Outcome != QuestionOutcomeAnswered:
		case item.Secret:
			lines = append(lines, "→ (kept secret)")
		case item.Answer != "":
			lines = append(lines, "→ "+item.Answer)
		}
	}
	end := ""
	switch q.Outcome {
	case QuestionOutcomeApproved:
		end = "Approved"
	case QuestionOutcomeDeclined:
		end = "Declined"
	case QuestionOutcomeUnanswered:
		end = "Not answered"
	}
	switch {
	case end != "" && q.Notes != "":
		lines = append(lines, "→ "+end+": "+q.Notes)
	case end != "":
		lines = append(lines, "→ "+end)
	case q.Notes != "":
		lines = append(lines, "→ "+q.Notes)
	}
	return strings.Join(lines, "\n")
}

// Declined reports whether r refuses a form of questions instead of answering it. Feedback may say why.
func (r QuestionAnswerRequest) Declined() bool {
	return !r.Approved && len(r.Answers) == 0 && len(r.Attachments) == 0
}
