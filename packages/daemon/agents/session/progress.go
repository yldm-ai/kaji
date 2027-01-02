//go:build !js

package session

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReportProgress takes over what a session says about its progress.
func (m *Manager) ReportProgress(req protocol.SessionProgressReport) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	if la.deleted || la.snap.Archived || la.snap.Status == protocol.SessionStatusClosed {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is archived or closed", req.SessionID)
	}
	red := m.redactorFor(la.snap)
	req.Activity = red.Redact(req.Activity)
	if req.Needs != nil {
		needs := make([]protocol.SessionNeed, len(req.Needs))
		for i, n := range req.Needs {
			n.Text = red.Redact(n.Text)
			needs[i] = n
		}
		req.Needs = needs
	}
	if req.Tests != nil {
		tests := *req.Tests
		tests.Summary = red.Redact(tests.Summary)
		req.Tests = &tests
	}
	next, err := la.snap.Progress.Apply(req, time.Now().UTC())
	if err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	changed := la.snap
	changed.Progress = next
	saved, err := m.store.SaveSession(changed)
	if err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	return saved, nil
}

// noteTodos follows the to-do list of turn turnID. Like setActivity it does not save the session; the end of the turn does.
func (m *Manager) noteTodos(la *liveSession, turnID string, todos []protocol.TodoItem) {
	la.mu.Lock()
	if la.deleted || la.snap.ActiveTurnID != turnID {
		la.mu.Unlock()
		return
	}
	next, changed := la.snap.Progress.WithTodos(todos, time.Now().UTC())
	if !changed {
		la.mu.Unlock()
		return
	}
	la.snap.Progress = next
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// resumeProgressLocked brings the progress in line with a message that starts or reaches a turn. The caller holds la.mu and saves the session. A turn that only goes on with the same work, such as a goal's, changes nothing.
func (la *liveSession) resumeProgressLocked(src *protocol.SessionMessageSource, sentFor string) {
	if src != nil {
		switch src.Kind {
		case protocol.SessionMessageKindGoal, protocol.SessionMessageKindUsageResume, protocol.SessionMessageKindModelBackup, protocol.SessionMessageKindCompactRetry, protocol.SessionMessageKindCompaction:
			return
		case protocol.SessionMessageKindRecheck:
			la.snap.Progress = la.snap.Progress.Rechecked(src.Event == recheckRestarted, time.Now().UTC())
			return
		}
	}
	answered := answersNeeds(src, sentFor)
	p := la.snap.Progress
	// A second piece of news that finds no new phase changes nothing about it.
	la.newsWhenDone = !answered && (p != nil && p.Phase == protocol.PhaseDone || la.newsWhenDone && (p == nil || p.Phase == ""))
	la.snap.Progress = p.Resumed(answered)
}

// answersNeeds reports whether a message is from a person or another session, which answers what the session said it needs. sentFor is SendSessionMessageRequest.SentFor.
func answersNeeds(src *protocol.SessionMessageSource, sentFor string) bool {
	if src == nil {
		// News of a pull request, a heartbeat or the word to go on after a restart looks like a user's message.
		return sentFor != protocol.SentForDaemon && !protocol.IsScheduleRunSource(sentFor)
	}
	switch src.Kind {
	case protocol.SessionMessageKindMessage, protocol.SessionMessageKindReply, protocol.SessionMessageKindPolicy:
		return true
	}
	return false
}

var errNothingRoutine = errors.New("the session does not wait for a routine answer only")

// Dispatched reports whether the session was given its work rather than started by a person who follows it (protocol.SessionDispatched).
func (m *Manager) Dispatched(snap protocol.SessionSnapshot) bool {
	ws, ok, err := m.store.GetWorkspace(snap.WorkspaceID)
	if err != nil || !ok {
		ws = protocol.Workspace{}
	}
	return protocol.SessionDispatched(snap, ws)
}

// NoteTrailingAsk has a session that was given its work wait for an answer when turn turnID ended with a question in plain text: nobody reads its reply, and without this the session would count as done. A session that says it is done, or said so before news woke it, or that has a session above it which reads the reply, waits only when the ask is routine. An approval outside of Kaji, such as the code of a device sign-in, counts in every session, also as a plain sentence: the work is not done without it.
func (m *Manager) NoteTrailingAsk(sessionID, turnID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	snap, ok := m.Get(sessionID)
	if !ok || !m.ReadyForChecks(sessionID) {
		return
	}
	if m.lastTurnReply(sessionID, turnID) == "" {
		return
	}
	// All of the reply counts, which a provider may have streamed in several rows, but not that of the turn before: with no message between them, as when Claude Code goes on by itself, the two stand side by side.
	reply := m.TurnReply(sessionID, turnID)
	ask, code := protocol.PendingApproval(reply)
	routine := false
	if ask == "" {
		if !m.Dispatched(snap) {
			return
		}
		ask, routine = protocol.TrailingAsk(reply)
	}
	if ask == "" {
		return
	}
	la.mu.Lock()
	p := la.snap.Progress
	done := p != nil && p.Phase == protocol.PhaseDone || la.newsWhenDone && (p == nil || p.Phase == "")
	if la.lastTurnID != turnID || !la.checksReadyLocked() || la.snap.WaitingOn != nil || len(la.snap.LaterMessages) > 0 || p.NeedsSince() != nil ||
		code == "" && !routine && (snap.ParentSessionID != "" || done) {
		la.mu.Unlock()
		return
	}
	changed := la.snap
	ask = m.redactorFor(la.snap).Redact(ask)
	if code != "" {
		changed.Progress = p.AwaitsApproval(ask, code, time.Now().UTC())
	} else {
		changed.Progress = p.Asked(ask, routine, time.Now().UTC())
	}
	saved, err := m.store.SaveSession(changed)
	if err != nil {
		la.mu.Unlock()
		return
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
}

// routineOnlyLocked reports whether the session is at rest and needs nothing but answers to routine asks. Caller holds la.mu.
func (la *liveSession) routineOnlyLocked() bool {
	p := la.snap.Progress
	return p.NeedsSince() != nil && la.checksReadyLocked() && !slices.ContainsFunc(p.Needs, func(n protocol.SessionNeed) bool { return !n.Routine })
}

// SendRoutineAnswer tells a session that stopped with nothing but routine asks to go on. deliverPrompt refuses it when the session has gone on, or needs something else, meanwhile.
func (m *Manager) SendRoutineAnswer(sessionID string) error {
	if !m.ReadyForChecks(sessionID) {
		return errNothingRoutine
	}
	_, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: protocol.RoutineAnswer}, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindPolicy, Title: "Standing policy"})
	return err
}
