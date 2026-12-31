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
	// startedByLabel names who started the session and gave it the work it does: another session, by its reference (protocol.SessionRef) when that is on another host, or protocol.ScheduleRunSource of a run. It is written as the session is created, and only the user ends it, by going on with the session.
	startedByLabel = "kaji.started-by"
	// startedForLabel is the operation of the session in startedByLabel that this one works for.
	startedForLabel = "kaji.started-for"
	// operationLabel is what the session's turns are about: the turn that the user's or another session's last message began, or protocol.ScheduleRunSource of a run. Reports and whatever else the daemon sends belong to the operation they are about.
	operationLabel = "kaji.operation"
	// stoppedLabel is set from Stop until somebody speaks to the session.
	stoppedLabel = "kaji.stopped"
	// stoppedWithLabel lists the sessions that were stopped with this one, until the model was told.
	stoppedWithLabel = "kaji.stopped-with"
)

// ErrStopped refuses a message that is not worth waiting until the user speaks to a stopped session.
var ErrStopped = errors.New("the session was stopped and waits for the user")

var errSenderStopped = errors.New("the user stopped this session and what it started. Start nobody and send nothing until the user speaks to you again")

// stoppedSessions are those with a stoppedLabel, and the operations that were stopped since the daemon began. It has a lock of its own, so that a session can be asked about while the lock of another one is held.
type stoppedSessions struct {
	mu    sync.RWMutex
	ids   map[string]bool
	ended map[string]bool
}

func (s *stoppedSessions) end(operation string) {
	if operation == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended == nil {
		s.ended = map[string]bool{}
	}
	s.ended[operation] = true
}

func (s *stoppedSessions) hasEnded(operation string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ended[operation]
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
	la, ok := m.lookup(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	held := m.stops.has(sessionID)
	worked, err := m.stopTree(sessionID, sessionID, map[string]bool{})
	if !worked && !held {
		// There was nothing to stop, so nothing has to wait for the user either.
		la.mu.Lock()
		if len(la.snap.QueuedMessages) == 0 {
			m.liftStopLocked(la)
			if saved, err := m.saveLocked(la); err == nil {
				la.snap = saved
			}
		}
		la.mu.Unlock()
	}
	return err
}

// StopOperation ends one operation of the session: its turn if that is about it, and what it started. The session itself and whatever else it started go on.
func (m *Manager) StopOperation(sessionID, operation string) {
	la, ok := m.lookup(sessionID)
	if !ok || operation == "" {
		return
	}
	m.stops.end(operation)
	la.mu.Lock()
	// Without the label the turn began under a version that did not write it.
	now, provider := la.snap.Labels[operationLabel], la.snap.Provider
	current := now == operation || now == ""
	var waiting []string
	for _, q := range la.snap.QueuedMessages {
		if q.SentFor == operation {
			waiting = append(waiting, q.ID)
		}
	}
	la.mu.Unlock()
	for _, id := range waiting {
		_, _ = m.RemoveQueuedMessage(sessionID, id)
	}
	if current {
		m.dropUsageWait(sessionID)
		_ = m.Abort(sessionID)
		if m.hasBackgroundSubagents(sessionID) {
			m.releaseProviderSession(sessionID, provider)
		}
	}
	if _, err := m.stopStarted(sessionID, sessionID, operation, map[string]bool{sessionID: true}); err != nil {
		log.Printf("session %s: stop what %s started: %v", sessionID, operation, err)
	}
}

// starterOf returns whom req's session will work for and on which operation, "" for one of the user or of an engine that directs its sessions itself. A session that was stopped starts nobody: its last tool calls can still be on their way.
func (m *Manager) starterOf(req protocol.CreateSessionRequest) (startedBy, operation string, err error) {
	if req.Config.Labels["kaji.bot_role"] == "studio" {
		return "", "", nil
	}
	by := cmp.Or(req.Config.StartedBy, req.CallerSessionID)
	switch {
	case by == protocol.StartedByUser:
		// The user gave the caller new work, whose report it has to hear.
		m.LiftStop(req.CallerSessionID)
		return "", "", nil
	case protocol.IsScheduleRunSource(by):
		return by, by, nil
	}
	if serverID, id, ok := protocol.ParseSessionRef(by); ok && serverID != "" {
		if serverID != m.elsewhere.host() {
			return by, "", nil
		}
		by = id
	}
	la, ok := m.lookup(by)
	if !ok {
		return "", "", nil
	}
	la.mu.Lock()
	operation = cmp.Or(req.Operation, la.snap.Labels[operationLabel])
	la.mu.Unlock()
	if m.starterStopped(by, operation) {
		return "", "", errSenderStopped
	}
	return by, operation, nil
}

// starterStopped reports whether the user stopped the session or this operation of it.
func (m *Manager) starterStopped(sessionID, operation string) bool {
	return m.stops.has(sessionID) || m.stops.hasEnded(operation)
}

// OperationOf returns what the session works on now. Whoever starts a session for it only after a longer preparation passes this on with the request, so that a stop in between counts.
func (m *Manager) OperationOf(sessionID string) string {
	snap, _ := m.Get(sessionID)
	return snap.Labels[operationLabel]
}

// SendFirstPrompt sends the prompt that a session was created for, when that did not come with its creation. It is a message of whoever started the session. When that one was stopped meanwhile, the session goes again, since it would stay empty.
func (m *Manager) SendFirstPrompt(req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, error) {
	if snap, ok := m.Get(req.SessionID); ok {
		req.SentFor, req.Automation = snap.Labels[startedByLabel], snap.Labels[protocol.LabelAutomation]
	}
	snap, err := m.SendMessage(req)
	if errors.Is(err, errSenderStopped) {
		if err := m.Delete(req.SessionID); err != nil {
			log.Printf("session %s: remove it unused: %v", req.SessionID, err)
		}
	}
	return snap, err
}

// stopTree reports whether anything was at work in the session or under it. root is the session the user stopped.
func (m *Manager) stopTree(sessionID, root string, seen map[string]bool) (worked bool, err error) {
	seen[sessionID] = true
	// First of all, so that nothing that ends or begins from here on starts a turn.
	m.holdStopped(sessionID, nil)
	atWork, between := m.workOf(sessionID)
	worked = atWork || between
	err = m.Abort(sessionID)
	if la, ok := m.lookup(sessionID); ok {
		la.mu.Lock()
		provider := la.snap.Provider
		// It would have gone on by itself with a prompt that waits, or with what it waits for.
		worked = worked || len(la.snap.QueuedMessages) > 0 || la.snap.WaitingOn != nil
		la.mu.Unlock()
		if m.hasBackgroundSubagents(sessionID) {
			worked = true
			// They live in the provider's process and have no stop of their own.
			m.releaseProviderSession(sessionID, provider)
		}
	}
	started, startedErr := m.stopStarted(sessionID, root, "", seen)
	worked, err = worked || started, errors.Join(err, startedErr)
	if !atWork && !between {
		// No turn ends that would tell the sessions which wait for this one.
		if child, ok := m.Get(sessionID); ok {
			for _, sub := range m.subsForChild(sessionID) {
				if sub.FollowingSince != nil {
					worked = true
					m.endSubscription(sub, child, finishNotice{reason: "was canceled", event: protocol.SessionNotificationErrored}, "")
				}
			}
		}
	}
	return worked, err
}

// stopStarted stops what the session started, or only what it started for one operation, and reports whether anything of it was at work. root is that of stopTree.
func (m *Manager) stopStarted(sessionID, root, operation string, seen map[string]bool) (worked bool, err error) {
	for _, sw := range m.Swarms() {
		if sw.CallerSessionID == sessionID && (operation == "" || sw.Operation == operation) {
			worked = m.EndSwarm(sw.ID) == nil || worked
		}
	}
	var with []string
	for _, sub := range m.FinishSubscriptions(sessionID) {
		if r := sub.Remote; r != nil && !sub.Done && !m.isSwarm(sub.GroupID) && operation == "" && !m.elsewhere.has(sub.ChildSessionID) {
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
		if operation != "" && sub.Operation != operation || sub.Outcome == protocol.RemoteStopDone || sub.Outcome == protocol.RemoteStopLeft {
			// Since the last stop it has nothing to do for this session.
			continue
		}
		if !m.endedElsewhere(sub) {
			with = append(with, sub.Ref())
		}
		// As with one of this host, it hears nothing of its own stop.
		m.unfollowElsewhere(sub.LeadSessionID, sub.Ref())
		m.stopElsewhere(sub, root)
	}
	for _, id := range m.startedBy(sessionID, operation) {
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

// startedBy lists the sessions of this host that work for sessionID, on the operation or, with none given, on any.
func (m *Manager) startedBy(sessionID, operation string) (ids []string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, la := range m.sessions {
		la.mu.Lock()
		if la.snap.Labels[startedByLabel] == sessionID && la.snap.SideChatOf == "" && (operation == "" || la.snap.Labels[startedForLabel] == operation) {
			ids = append(ids, id)
		}
		la.mu.Unlock()
	}
	slices.Sort(ids)
	return ids
}

// holdStopped marks a session as stopped, or adds to a stopped one the sessions that were stopped together with it.
func (m *Manager) holdStopped(sessionID string, with []string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.deleted || with != nil && !m.stops.has(sessionID) {
		// Somebody spoke to it meanwhile, or only one of its operations was stopped.
		return
	}
	m.stops.set(sessionID, true)
	m.stops.end(la.snap.Labels[operationLabel])
	ids := strings.FieldsFunc(la.snap.Labels[stoppedWithLabel], func(r rune) bool { return r == ',' })
	for _, id := range with {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{stoppedLabel: "true", stoppedWithLabel: strings.Join(ids, ",")})
	if saved, err := m.saveLocked(la); err == nil {
		la.snap = saved
	}
}

// LiftStop lets a stopped session start turns again, as a message of the user does.
func (m *Manager) LiftStop(sessionID string) { _ = m.liftStopFor(sessionID, "") }

// liftStopFor is LiftStop on behalf of the session callerID, whose last tool calls can still be on their way after its own stop. A stop holds the caller before the sessions it started, so either it is seen here or it holds this one afterwards.
func (m *Manager) liftStopFor(sessionID, callerID string) error {
	la, ok := m.lookup(sessionID)
	if !ok || !m.stops.has(sessionID) {
		return nil
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if m.stops.has(callerID) {
		return errSenderStopped
	}
	m.liftStopLocked(la)
	if saved, err := m.saveLocked(la); err == nil {
		la.snap = saved
	}
	return nil
}

// liftStopLocked is LiftStop for whoever holds la.mu and saves la.snap.
func (m *Manager) liftStopLocked(la *liveSession) {
	if m.stops.has(la.snap.ID) {
		m.stops.set(la.snap.ID, false)
		la.spokenAfterTurnID = la.snap.ActiveTurnID
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{stoppedLabel: ""})
	}
}

// goesOnLocked reports whether the queue runs once the stopped turn has ended, because somebody spoke to the session while it still did. The caller holds la.mu.
func (m *Manager) goesOnLocked(la *liveSession, turnID string) bool {
	return la.spokenAfterTurnID == turnID && !m.stops.has(la.snap.ID)
}

// MayStart refuses what a tool call of a stopped session would set going, since its last calls can still be on their way. An empty sessionID is the user.
func (m *Manager) MayStart(sessionID string) error {
	if m.stops.has(sessionID) {
		return errSenderStopped
	}
	return nil
}

// Stopped reports whether the session was stopped and nobody has spoken to it since.
func (m *Manager) Stopped(sessionID string) bool { return m.stops.has(sessionID) }

// operationBehind returns the operation of the session src names that a message from there is about, "" without one: a report is about what its session was started for, a message about what the sender works on now.
func (m *Manager) operationBehind(src *protocol.SessionMessageSource) string {
	if src == nil || src.SessionID == "" {
		return ""
	}
	snap, _ := m.Get(src.SessionID)
	switch src.Kind {
	case protocol.SessionMessageKindMessage:
		return snap.Labels[operationLabel]
	case protocol.SessionMessageKindNotification, protocol.SessionMessageKindQuestion:
		return snap.Labels[startedForLabel]
	}
	return ""
}

// arriveLocked takes note of who speaks as a message arrives, before it starts a turn, joins one or waits: from here on it no longer matters how long it waits. The user takes the session over, and whoever speaks to a stopped one lets it start turns again. about is operationBehind. The caller holds la.mu and saves la.snap.
func (m *Manager) arriveLocked(la *liveSession, src *protocol.SessionMessageSource, sentFor, about string) {
	switch {
	case src == nil:
		if strings.Contains(sentFor, "/") {
			// A session on another host speaks.
			break
		}
		if sentFor != "" {
			return
		}
		if la.snap.Labels[startedByLabel] != "" {
			la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{startedByLabel: "", startedForLabel: ""})
		}
	case src.Kind == protocol.SessionMessageKindMessage:
		if src.SessionID == la.snap.Labels[startedByLabel] && about != "" && about != la.snap.Labels[startedForLabel] {
			la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{startedForLabel: about})
		}
	case src.Kind != protocol.SessionMessageKindReply || src.Event != "":
		return
	}
	la.parked = false
	m.liftStopLocked(la)
}

// waitsForUserLocked reports whether a message must not start a turn, because the session was stopped and nobody has spoken to it since. queued is that of deliverPrompt. The caller holds la.mu.
func (m *Manager) waitsForUserLocked(la *liveSession, src *protocol.SessionMessageSource, queued bool) bool {
	if !m.stops.has(la.snap.ID) {
		return false
	}
	// The turn of a message that was on its way to it begins and is stopped at once, so that whoever waits for that message hears of it.
	begins := queued && la.stopHandover
	if src == nil {
		return !begins
	}
	switch src.Kind {
	case protocol.SessionMessageKindNotification, protocol.SessionMessageKindLock, protocol.SessionMessageKindQuestion:
		return true
	case protocol.SessionMessageKindReply:
		// Without an answer the session was to go on by itself.
		return src.Event != "" || !begins
	case protocol.SessionMessageKindMessage:
		return m.stops.has(src.SessionID) || !begins
	}
	return false
}

// senderStoppedLocked reports whether a prompt comes from a session that was stopped, whose last tool calls can still be on their way, or is the first one of a session that was stopped before it came. The caller holds la.mu.
func (m *Manager) senderStoppedLocked(la *liveSession, src *protocol.SessionMessageSource, sentFor string) bool {
	if src != nil {
		return src.Kind == protocol.SessionMessageKindMessage && m.stops.has(src.SessionID)
	}
	if sentFor == "" || sentFor == protocol.SentForDaemon || sentFor == protocol.SentForSwarm || protocol.IsScheduleRunSource(sentFor) {
		return false
	}
	if strings.Contains(sentFor, "/") {
		// The host of that session knows whether it was stopped, and what it sends later on is new work.
		return m.stops.has(la.snap.ID) && la.snap.LastSequence == 0
	}
	return m.stops.has(sentFor) || m.stops.has(la.snap.ID)
}

// takeWorkLocked notes which operation the turn that starts is about and returns the note about a stop before it for the model. about is operationBehind. The caller holds la.mu and saves la.snap.
func (m *Manager) takeWorkLocked(la *liveSession, turnID string, src *protocol.SessionMessageSource, sentFor, about string) (note string) {
	was := la.snap.Labels[operationLabel]
	labels := map[string]string{operationLabel: was}
	switch {
	case protocol.IsScheduleRunSource(sentFor):
		labels[operationLabel] = sentFor
	case src == nil && sentFor != protocol.SentForDaemon && sentFor != protocol.SentForSwarm, src != nil && src.Kind == protocol.SessionMessageKindMessage:
		labels[operationLabel] = turnID
	case about != "" && !m.stops.hasEnded(about):
		labels[operationLabel] = about
	case was == "" || m.stops.hasEnded(was):
		labels[operationLabel] = turnID
	}
	if with := la.snap.Labels[stoppedWithLabel]; with != "" && !m.stops.has(la.snap.ID) {
		labels[stoppedWithLabel] = ""
		note = m.stoppedWithNote(la.snap.ID, strings.Split(with, ","))
	}
	if note != "" || labels[operationLabel] != was {
		la.snap.Labels = mergeLabels(la.snap.Labels, labels)
	}
	return note
}

// startedWorkGoesOn reports whether something the session started is still at work.
func (m *Manager) startedWorkGoesOn(sessionID string, seen map[string]bool) bool {
	seen[sessionID] = true
	if slices.ContainsFunc(m.FinishSubscriptions(sessionID), func(s store.FinishSubscription) bool { return s.GroupID != "" && !s.Done && m.isSwarm(s.GroupID) }) {
		return true
	}
	return slices.ContainsFunc(m.startedBy(sessionID, ""), func(id string) bool {
		if seen[id] {
			return false
		}
		atWork, between := m.workOf(id)
		return atWork || between || m.startedWorkGoesOn(id, seen)
	})
}
