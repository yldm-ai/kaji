//go:build !js

package server

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// routineAnswersMost is how often a session is answered within routineAnswersWithin. One that asks more often does not get on by being told to, so a person has to look.
	routineAnswersMost   = 3
	routineAnswersWithin = time.Hour
	// routineAnswerTimeout bounds how long a host may take to answer its session.
	routineAnswerTimeout = 30 * time.Second
)

// routineAnswers are the routine asks of one session that the center had answered.
type routineAnswers struct {
	// last is since when the session had waited at the last try, which is made once.
	last time.Time
	at   []time.Time
}

// answersLocked reports whether the center has the wait of s answered, so that nobody has to be told of it: s was given its work, stopped, and needs nothing but answers to routine asks. A permission is never routine. That holds as soon as the link of h is up: what the host said about the time without one is taken over before h is current, and the center answers it right after.
//
// Note: why the host judges and answers and the center decides, see .agents/notes/implemented/feature/2026-12-27-routine-asks-are-answered-by-policy.md.
func (c *controlCenter) answersLocked(h *controlHost, cfg protocol.ControlCenterConfig, s protocol.ControlSession, now time.Time) bool {
	if !cfg.AnswersRoutine() || h != c.local && !h.online || s.State != protocol.HookStateNeedsInput || s.NeedsInputSince == nil {
		return false
	}
	if !s.Dispatched && c.taskOfLocked(h.serverID, s.ID) == "" {
		return false
	}
	needs := s.AllNeeds()
	if len(needs) == 0 || slices.ContainsFunc(needs, func(n protocol.ControlNeed) bool { return !n.Routine }) {
		return false
	}
	a := h.answers[s.ID]
	if a == nil {
		return true
	}
	recent := 0
	for _, at := range a.at {
		if now.Sub(at) < routineAnswersWithin {
			recent++
		}
	}
	return recent < routineAnswersMost && !a.last.Equal(*s.NeedsInputSince)
}

// answerLocked has the hosts answer the sessions of h that only ask for routine things.
func (c *controlCenter) answerLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	if !c.current(h) {
		return
	}
	maps.DeleteFunc(h.answers, func(id string, _ *routineAnswers) bool {
		_, ok := h.sessions[id]
		return !ok
	})
	for id, s := range h.sessions {
		if !c.answersLocked(h, cfg, s, now) {
			continue
		}
		if h.answers == nil {
			h.answers = map[string]*routineAnswers{}
		}
		a := h.answers[id]
		if a == nil {
			a = &routineAnswers{}
			h.answers[id] = a
		}
		a.last = *s.NeedsInputSince
		a.at = append(slices.DeleteFunc(a.at, func(at time.Time) bool { return now.Sub(at) >= routineAnswersWithin }), now)
		cli, since := h.cli, a.last
		go func() {
			var err error
			if h == c.local {
				_, err = c.d.autoAnswer(id)
			} else {
				ctx, cancel := context.WithTimeout(c.stopped, routineAnswerTimeout)
				defer cancel()
				err = cli.Call(ctx, protocol.MsgSessionAutoAnswerReq, protocol.SessionAutoAnswerRequest{SessionID: id}, &protocol.SessionAutoAnswerResponse{})
			}
			if err != nil {
				c.notAnswered(h, id, since, err)
			}
		}()
	}
}

// notAnswered sends the question that was held back because it was to be answered, unless the session goes on meanwhile.
func (c *controlCenter) notAnswered(h *controlHost, sessionID string, since time.Time, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := h.sessions[sessionID]
	if c.closed || !ok || s.State != protocol.HookStateNeedsInput || s.NeedsInputSince == nil || !s.NeedsInputSince.Equal(since) {
		return
	}
	c.d.logger().Warn("control center: a routine ask was not answered", "session", sessionID, "host", h.name, "error", err)
	c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionQuestion, Session: &s.HookSession, State: s.State, NeedsInputSince: s.NeedsInputSince, Needs: s.AllNeeds(), Progress: s.Progress})
}

// autoAnswer answers a session of this daemon that waits for nothing but routine asks, and records it as session.auto_answered. It judges the asks as they are now, whoever wants them answered.
func (d *Daemon) autoAnswer(sessionID string) (protocol.SessionAutoAnswerResponse, error) {
	var res protocol.SessionAutoAnswerResponse
	snap, ok := d.sessions.Get(sessionID)
	if !ok {
		return res, errors.New("session not found")
	}
	s := d.controlSession(snap)
	needs := s.AllNeeds()
	if s.State != protocol.HookStateNeedsInput || len(needs) == 0 || slices.ContainsFunc(needs, func(n protocol.ControlNeed) bool { return !n.Routine }) {
		return res, errors.New("the session does not wait for a routine answer only")
	}
	res.Answer = protocol.RoutineAnswer
	if len(snap.PendingQuestions) == 0 {
		if err := d.sessions.SendRoutineAnswer(sessionID); err != nil {
			return protocol.SessionAutoAnswerResponse{}, err
		}
	} else {
		var said []string
		for _, q := range snap.PendingQuestions {
			answers, ok := protocol.RoutineAnswers(q)
			if !ok {
				return protocol.SessionAutoAnswerResponse{}, errors.New("the session asks for more than a routine answer")
			}
			if err := d.sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: sessionID, QuestionID: q.ID, Approved: true, Answers: answers}); err != nil {
				return protocol.SessionAutoAnswerResponse{}, err
			}
			for _, k := range slices.Sorted(maps.Keys(answers)) {
				said = append(said, answers[k])
			}
		}
		res.Answer = strings.Join(slices.Compact(said), "; ")
	}
	d.eventHooks.publish(protocol.HookEvent{Type: protocol.HookSessionAnswered, Session: &s.HookSession, State: s.State, NeedsInputSince: s.NeedsInputSince, Needs: protocol.WithAges(needs, time.Now()), Answer: res.Answer})
	return res, nil
}
