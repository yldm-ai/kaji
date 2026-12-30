package state

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// openAnswer is a pending question the user began to answer, and the host it is on.
type openAnswer struct {
	host, sessionID string
	question        protocol.SessionQuestionRequest
}

// watchOpenAnswers returns what was written for a question that its session no longer asks to the message box of that session (returnAnswer).
func (s *AppState) watchOpenAnswers(cx *core.Scope) {
	cx.Effect(func() {
		if len(s.QuestionAnswers.Get()) == 0 && len(s.QuestionDrafts.Get()) == 0 {
			return
		}
		s.ActiveHostID.Get()
		s.Sessions.Get()
		cx.Untrack(s.returnAnswers)
	})
}

// noteOpenAnswer remembers question questionID while the user answers it, in words or with files, when a session of the active host asks it. A question on another host keeps its answer, as that host's sessions come and go with the connection.
func (s *AppState) noteOpenAnswer(questionID string) {
	if _, ok := s.openAnswers[questionID]; !ok {
		s.keepOpenAnswer(s.openAnswerOf(questionID))
	}
}

// openAnswerOf is question questionID with the session of the active host that asks it, empty when none does.
func (s *AppState) openAnswerOf(questionID string) openAnswer {
	for _, a := range s.Sessions.GetUntracked() {
		if i := asked(a, questionID); i >= 0 {
			return openAnswer{host: s.ActiveHostID.GetUntracked(), sessionID: a.ID, question: a.PendingQuestions[i]}
		}
	}
	return openAnswer{}
}

// keepOpenAnswer remembers that the user is answering o, unless it is empty.
func (s *AppState) keepOpenAnswer(o openAnswer) {
	if o.question.ID == "" {
		return
	}
	if s.openAnswers == nil {
		s.openAnswers = map[string]openAnswer{}
	}
	s.openAnswers[o.question.ID] = o
}

// asked is the place of question questionID among those a waits for, -1 when it does not ask it.
func asked(a protocol.SessionSnapshot, questionID string) int {
	return slices.IndexFunc(a.PendingQuestions, func(q protocol.SessionQuestionRequest) bool { return q.ID == questionID })
}

// returnAnswers returns every answer whose question is gone. A session that is not listed, as while another host shows, says nothing about its questions.
func (s *AppState) returnAnswers() {
	for id, o := range s.openAnswers {
		if o.host != s.ActiveHostID.GetUntracked() {
			continue
		}
		i := slices.IndexFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == o.sessionID })
		if i < 0 || asked(s.Sessions.GetUntracked()[i], id) >= 0 {
			continue
		}
		delete(s.openAnswers, id)
		s.returnAnswer(o)
	}
}

// returnAnswer brings back what was written and attached for a question that is gone.
func (s *AppState) returnAnswer(o openAnswer) {
	id := o.question.ID
	e := ComposerDraftEntry{Text: s.QuestionAnswers.GetUntracked()[id].written(o.question)}
	for _, item := range o.question.Questions {
		e.Attachments = append(e.Attachments, s.QuestionDrafts.GetUntracked()[id][QuestionAnswerKey(item)]...)
	}
	s.clearQuestionDraft(id)
	s.bringBack(o, e)
}

// bringBack puts e, which was meant for question o, into the session's message box when that is empty, else into the stash. It is never sent by itself.
func (s *AppState) bringBack(o openAnswer, e ComposerDraftEntry) {
	if e.empty() {
		return
	}
	key := hostDraftKey(o.host, "session:"+o.sessionID)
	cur := s.Chat.Draft(key)
	if (strings.TrimSpace(cur.Text) != "" || len(cur.Attachments) > 0) && s.Chat.keepInStash(e) == nil {
		s.NotifyInfo(locales.QuestionAnswerStashed(s.Scope))
		return
	}
	// With no room in the stash the answer goes before what is in the box, so that nothing is lost.
	s.Chat.RestoreDraft(key, e.Text, e.Attachments)
	s.NotifyInfo(locales.QuestionAnswerReturned(s.Scope))
}

// written is what the user wrote themself for q: the answers that are none of the options, and the notes. A password stays out, as it was meant for the question alone.
func (a QuestionAnswer) written(q protocol.SessionQuestionRequest) string {
	var parts []string
	for _, item := range q.Questions {
		if item.Secret {
			continue
		}
		own := slices.DeleteFunc(pickedOptions(item, a.Picked[QuestionAnswerKey(item)]), func(p string) bool {
			return slices.ContainsFunc(item.Options, func(o protocol.SessionQuestionOption) bool { return o.Label == p })
		})
		parts = append(parts, strings.TrimSpace(strings.Join(own, ", ")))
	}
	parts = append(parts, strings.TrimSpace(a.Notes))
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), "\n\n")
}
