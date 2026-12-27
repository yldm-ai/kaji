//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Stop is about the work, not about one turn: it ends the turn of a session and everything the session started, at every depth, and what is left to be told about that work waits until somebody speaks to the session again. Abort ends one turn only.

const (
	// startedByLabel names the session that started this one and gave it the work it does, by a reference (protocol.SessionRef) when that is on another host. A session the user goes on with loses it.
	startedByLabel = "kaji.started-by"
	// stoppedLabel is set from Stop until the next message that may start a turn. It lists the sessions that were stopped with this one, or is "-" without any.
	stoppedLabel = "kaji.stopped"
)

var errSenderStopped = errors.New("the user stopped this session and what it started. Start nobody and send nothing until the user speaks to you again")

// stoppedSessions are those with a stoppedLabel. It has a lock of its own, so that a session can be asked about while the lock of another one is held.
type stoppedSessions struct {
	mu  sync.RWMutex
	ids map[string]bool
}

func (s *stoppedSessions) set(id string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !on {
		delete(s.ids, id)
		return
	}
	if s.ids == nil {
		s.ids = map[string]bool{}
	}
	s.ids[id] = true
}

func (s *stoppedSessions) has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ids[id]
}

// Stop ends the session's turn and everything the session started: its subagents and theirs, its swarms and the subagents its provider keeps in the background. What the user started or goes on with stays, whoever is its parent.
func (m *Manager) Stop(sessionID string) error {
	if _, ok := m.lookup(sessionID); !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	_, err := m.stopTree(sessionID, sessionID, map[string]bool{})
	return err
}

// starterOf returns the session that req's session will work for, "" for one of the user or of an engine that directs its sessions itself. A session that was stopped starts nobody: its last tool calls can still be on their way.
func (m *Manager) starterOf(req protocol.CreateSessionRequest) (string, error) {
	caller, role := req.CallerSessionID, req.Config.Labels["kaji.bot_role"]
	if role == "studio" {
		return "", nil
	}
	if caller == "" {
		serverID, id, ok := protocol.ParseSessionRef(req.Config.StartedBy)
		switch {
		case !ok || serverID == "":
			return "", nil
		case serverID != m.elsewhere.host():
			return req.Config.StartedBy, nil
		}
		caller = id
	}
	if caller != "" && m.stops.has(caller) {
		if role == "" {
			return "", errSenderStopped
		}
		// The user or a schedule gave the bot new work, whose report it has to hear.
		m.stops.set(caller, false)
	}
	return caller, nil
}

// stopTree reports whether anything was at work in the session or under it. root is the session the user stopped.
func (m *Manager) stopTree(sessionID, root string, seen map[string]bool) (worked bool, err error) {
	seen[sessionID] = true
	// First of all, so that nothing that ends or begins from here on starts a turn.
	m.holdStopped(sessionID, nil)
	atWork, between := m.workOf(sessionID)
	worked = atWork
	err = m.Abort(sessionID)
	for _, sw := range m.Swarms() {
		if sw.CallerSessionID == sessionID {
			worked = m.EndSwarm(sw.ID) == nil || worked
		}
	}
	if la, ok := m.lookup(sessionID); ok && m.hasBackgroundSubagents(sessionID) {
		worked = true
		la.mu.Lock()
		provider := la.snap.Provider
		la.mu.Unlock()
		// They live in the provider's process and have no stop of their own.
		m.releaseProviderSession(sessionID, provider)
	}
	var with []string
	for _, sub := range m.FinishSubscriptions(sessionID) {
		if r := sub.Remote; r != nil && !sub.Done && !m.isSwarm(sub.GroupID) {
			with = append(with, sub.ChildSessionID)
			m.dropSubscription(sub.ID)
			if hosts := m.remoteSessions(); hosts != nil {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), remoteWait)
					defer cancel()
					if err := hosts.Call(ctx, r.ServerID, protocol.MsgAbortSessionReq, protocol.SessionAbortRequest{SessionID: r.SessionID}, nil); err != nil {
						log.Printf("session %s: stop its subagent on %s: %v", sessionID, r.HostName, err)
					}
				}()
			}
		}
	}
	for _, sub := range m.elsewhere.of(sessionID) {
		if !m.endedElsewhere(sub) {
			with = append(with, sub.Ref())
		}
		m.stopElsewhere(sub, root)
	}
	for _, id := range m.startedBy(sessionID) {
		if seen[id] {
			continue
		}
		// It hears nothing of its own stop: the note with the user's next message names who was stopped.
		for _, sub := range m.FinishSubscriptions(sessionID) {
			if sub.ChildSessionID == id && !sub.Done && !m.isSwarm(sub.GroupID) {
				m.dropSubscription(sub.ID)
			}
		}
		childWorked, childErr := m.stopTree(id, root, seen)
		if childWorked {
			with = append(with, id)
		}
		err = errors.Join(err, childErr)
	}
	if len(with) > 0 {
		worked = true
		m.holdStopped(sessionID, with)
	}
	if !atWork && !between {
		// No turn ends that would tell the sessions which wait for this one.
		if child, ok := m.Get(sessionID); ok {
			for _, sub := range m.subsForChild(sessionID) {
				if sub.FollowingSince != nil {
					m.endSubscription(sub, child, finishNotice{reason: "was canceled", event: protocol.SessionNotificationErrored}, "")
				}
			}
		}
	}
	return worked, err
}

// workOf reports whether the session has a turn or goes on by itself, and whether it is between two turns.
func (m *Manager) workOf(sessionID string) (atWork, between bool) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false, false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.snap.ActiveTurnID != "" || la.snap.Status == protocol.SessionStatusInitializing || la.snap.UsageLimit.WaitingForReset(), la.handover != nil
}

func (m *Manager) isSwarm(groupID string) bool {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	_, ok := m.orch.swarms[groupID]
	return ok
}

// startedBy lists the sessions of this host that work for sessionID.
func (m *Manager) startedBy(sessionID string) (ids []string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, la := range m.sessions {
		la.mu.Lock()
		if la.snap.Labels[startedByLabel] == sessionID && la.snap.SideChatOf == "" {
			ids = append(ids, id)
		}
		la.mu.Unlock()
	}
	slices.Sort(ids)
	return ids
}

// holdStopped marks a session as stopped, with the sessions that were stopped together with it.
func (m *Manager) holdStopped(sessionID string, with []string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.deleted || with != nil && !m.stops.has(sessionID) {
		// Somebody spoke to it meanwhile.
		return
	}
	was := la.snap.Labels[stoppedLabel]
	if was == "-" {
		was = ""
	}
	ids := strings.FieldsFunc(was, func(r rune) bool { return r == ',' })
	for _, id := range with {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	m.stops.set(sessionID, true)
	la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{stoppedLabel: cmp.Or(strings.Join(ids, ","), "-")})
	if saved, err := m.saveLocked(la); err == nil {
		la.snap = saved
	}
}

// waitsForUserLocked reports whether a message must not start a turn, because the session was stopped and the message is about the work that ended. The caller holds la.mu.
func (m *Manager) waitsForUserLocked(la *liveSession, src *protocol.SessionMessageSource) bool {
	if src == nil || !m.stops.has(la.snap.ID) {
		return false
	}
	switch src.Kind {
	case protocol.SessionMessageKindNotification, protocol.SessionMessageKindLock, protocol.SessionMessageKindQuestion:
		return true
	case protocol.SessionMessageKindReply:
		// Without an answer the session was to go on by itself.
		return src.Event != ""
	case protocol.SessionMessageKindMessage:
		return m.stops.has(src.SessionID)
	}
	return false
}

// senderStoppedLocked reports whether a prompt comes from a session that was stopped, whose last tool calls can still be on their way. The caller holds la.mu.
func (m *Manager) senderStoppedLocked(la *liveSession, src *protocol.SessionMessageSource) bool {
	if src == nil {
		return la.firstPrompt && m.stops.has(la.snap.Labels[startedByLabel])
	}
	return src.Kind == protocol.SessionMessageKindMessage && m.stops.has(src.SessionID)
}

// takeWorkLocked notes for whom the session works as a prompt starts a turn, ends the hold of a stop and returns the note about that stop for the model. The caller holds la.mu and saves la.snap.
func (m *Manager) takeWorkLocked(la *liveSession, src *protocol.SessionMessageSource, sentFor string) (note string) {
	labels := map[string]string{}
	switch {
	case src == nil && sentFor != "":
		// The session that started it speaks for itself. Any other one changes nothing, as here.
		if _, id, ok := protocol.ParseSessionRef(sentFor); ok && protocol.ParseTaskDispatcher(la.snap.Labels[protocol.LabelDispatchedBy]).SessionID == id {
			labels[startedByLabel] = sentFor
		}
	case src == nil && !la.firstPrompt:
		labels[startedByLabel] = ""
	case src != nil && src.Kind == protocol.SessionMessageKindMessage && src.SessionID == la.snap.ParentSessionID:
		labels[startedByLabel] = src.SessionID
	}
	la.firstPrompt = false
	if with := la.snap.Labels[stoppedLabel]; with != "" {
		labels[stoppedLabel] = ""
		m.stops.set(la.snap.ID, false)
		if with != "-" {
			note = "Your last turn was stopped, and with it these sessions you had started: " + strings.ReplaceAll(with, ",", ", ") + ". Their work so far is kept as they left it. Do not go on with it, by yourself or through them, unless you are asked to." + m.stillElsewhere(la.snap.ID)
		}
	}
	for k, v := range labels {
		if la.snap.Labels[k] != v {
			la.snap.Labels = mergeLabels(la.snap.Labels, labels)
			break
		}
	}
	return note
}

// startedWorkGoesOn reports whether something the session started is still at work.
func (m *Manager) startedWorkGoesOn(sessionID string, seen map[string]bool) bool {
	seen[sessionID] = true
	if slices.ContainsFunc(m.FinishSubscriptions(sessionID), func(s store.FinishSubscription) bool { return s.GroupID != "" && !s.Done && m.isSwarm(s.GroupID) }) {
		return true
	}
	return slices.ContainsFunc(m.startedBy(sessionID), func(id string) bool {
		if seen[id] {
			return false
		}
		atWork, between := m.workOf(id)
		return atWork || between || m.startedWorkGoesOn(id, seen)
	})
}
