//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Relocating: a session at work on an overloaded host goes on on another one. Its turn is cut, the idle session moves as any other (session_move.go), and the session that continues it is told to go on. When the move fails, it goes on here. In between it reads as waiting, so nobody takes the cut turn for the end of the work, and the resume mark lets the next daemon go on with it if this one ends.

// relocation is a session on its way to another host.
type relocation struct {
	turnID string
	// done is closed once the session moved, goes on here or was taken over by somebody.
	done chan struct{}
}

func (r *relocation) of(turnID string) bool { return r != nil && r.turnID == turnID }

func (la *liveSession) endRelocationLocked() {
	if la.relocation != nil {
		close(la.relocation.done)
		la.relocation = nil
	}
}

var (
	errNotRelocatable = errors.New("the session cannot leave this host now")
	// errRelocationOver means that somebody stopped the session or gave it other work meanwhile.
	errRelocationOver = errors.New("the session was stopped or got other work before it could move")
)

// relocatableLabels are the labels a session may have to be moved without being asked. ImportMoved takes them along, or the session that continues it has no use for them. Any other label ties the session to something on this host, such as a schedule, a bot or a canvas, or would be lost.
var relocatableLabels = []string{protocol.LabelPlaced, protocol.LabelTaskID, protocol.LabelTaskKey, protocol.LabelDispatchedBy, protocol.LabelAutomation, operationLabel}

// Relocatable lists the sessions that can leave this host in the middle of their turn, the one that began it last first, as it has the least to lose. A turn younger than minTurn is left alone.
func (m *Manager) Relocatable(minTurn time.Duration) []protocol.SessionSnapshot {
	all := m.List("", false)
	parents := map[string]bool{}
	for _, a := range all {
		parents[a.ParentSessionID] = true
	}
	var out []protocol.SessionSnapshot
	for _, a := range all {
		if parents[a.ID] || len(m.subsForChild(a.ID)) > 0 || len(m.FinishSubscriptions(a.ID)) > 0 {
			continue
		}
		la, ok := m.lookup(a.ID)
		if !ok {
			continue
		}
		la.mu.Lock()
		if m.relocatableLocked(la) && time.Since(*la.snap.TurnStartedAt) >= minTurn {
			out = append(out, la.snap)
		}
		la.mu.Unlock()
	}
	slices.SortFunc(out, func(a, b protocol.SessionSnapshot) int {
		return cmp.Or(b.TurnStartedAt.Compare(*a.TurnStartedAt), strings.Compare(a.ID, b.ID))
	})
	return out
}

func (m *Manager) relocatableLocked(la *liveSession) bool {
	s := la.snap
	if s.Labels[protocol.LabelPlaced] == "" || !pausable(s) || s.TurnStartedAt == nil || la.cancelTurn == nil || la.relocation != nil || la.moving || la.rewinding || la.reattaching || la.handover != nil || la.deleted || la.retrying {
		return false
	}
	for k := range s.Labels {
		if !slices.Contains(relocatableLabels, k) {
			return false
		}
	}
	// Whoever gave it its work follows it where it is.
	if by := protocol.ParseTaskDispatcher(s.Labels[protocol.LabelDispatchedBy]).Kind; by == protocol.TaskBySession || by == protocol.TaskByBrain {
		return false
	}
	// Whoever waits for the end of the turn would get none, unless the wait goes along.
	if len(la.finishChans) > la.followers || m.stops.has(s.ID) {
		return false
	}
	return !s.Archived && s.ParentSessionID == "" && s.SideChatOf == "" && s.ProfileID == "" && s.Goal == nil && s.WaitingOn == nil && s.MoveProposal == nil && !ownLimits(s.Limits) &&
		len(s.QueuedMessages) == 0 && len(s.LaterMessages) == 0 && len(s.BackgroundWork) == 0 && !protocol.SessionNeedsInput(s) &&
		(s.Mode == protocol.SessionModeFullAccess || protocol.ClampSessionMode(s.Mode, protocol.SessionModeDefault) == s.Mode)
}

// ownLimits reports whether the session has limits that a move would leave behind. What it cost so far is none.
func ownLimits(l *protocol.SessionLimits) bool {
	return l != nil && (l.TurnMaxMinutes != nil || l.TurnMaxCostUSD != nil || l.MaxCostUSD != nil || l.Budget != nil || l.Stop != nil)
}

// BeginRelocation cuts the turn of a session that Relocatable listed and returns once the session is idle. Whoever calls it ends the relocation with EndMove or StayHere.
func (m *Manager) BeginRelocation(ctx context.Context, sessionID string) error {
	la, ok := m.lookup(sessionID)
	if !ok || len(m.subsForChild(sessionID)) > 0 {
		return errNotRelocatable
	}
	la.mu.Lock()
	if m.closing.Load() || !m.relocatableLocked(la) {
		la.mu.Unlock()
		return errNotRelocatable
	}
	prev := la.snap
	la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{resumeOnStartupLabel: "true"})
	saved, err := m.store.SaveSession(la.snap)
	if err != nil {
		la.snap = prev
		la.mu.Unlock()
		return err
	}
	la.snap = saved
	r := &relocation{turnID: saved.ActiveTurnID, done: make(chan struct{})}
	la.relocation = r
	ended := make(chan struct{})
	la.finishChans = append(la.finishChans, ended)
	cancel := la.cancelTurn
	la.mu.Unlock()
	cancel()
	select {
	case <-ended:
	case <-ctx.Done():
		// The agent does not stop. Once it does, the session is idle and StayHere has to have it go on.
		return ctx.Err()
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.relocation != r {
		return errRelocationOver
	}
	return nil
}

// StayHere has a session whose relocation failed go on on this host, unless somebody stopped it or gave it other work. It waits for a turn that has not ended yet.
func (m *Manager) StayHere(ctx context.Context, sessionID, prompt string) error {
	la, ok := m.lookup(sessionID)
	if !ok {
		return errNotRelocatable
	}
	for {
		la.mu.Lock()
		if la.relocation == nil || m.closing.Load() {
			la.mu.Unlock()
			return nil
		}
		if la.snap.Archived || m.stops.has(sessionID) {
			la.endRelocationLocked()
			la.dropResumeMarkLocked()
			la.snap.WaitingOn = nil
			saved, err := m.store.SaveSession(la.snap)
			if err == nil {
				la.snap = saved
			}
			la.mu.Unlock()
			if err == nil {
				m.broadcastUpdate(saved)
			}
			return err
		}
		ended := la.settling
		if la.cancelTurn != nil {
			ended = make(chan struct{})
			la.finishChans = append(la.finishChans, ended)
		}
		la.mu.Unlock()
		if ended == nil {
			break
		}
		select {
		case <-ended:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// The turn that starts ends the relocation.
	_, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: prompt, SentFor: protocol.SentForDaemon})
	if err != nil {
		la.mu.Lock()
		la.endRelocationLocked()
		la.mu.Unlock()
	}
	return err
}

// MovedOn ends the relocation of a session that moved. told says that the session which continues it knows that it has to go on.
func (m *Manager) MovedOn(sessionID string, told bool) error {
	la, ok := m.lookup(sessionID)
	if !ok {
		return errNotRelocatable
	}
	la.mu.Lock()
	la.endRelocationLocked()
	if !told || la.snap.Labels[protocol.LabelGoOnThere] == "" {
		la.mu.Unlock()
		return nil
	}
	la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{protocol.LabelGoOnThere: ""})
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return err
	}
	m.broadcastUpdate(saved)
	return nil
}

// StartsWithFullAccess reports whether a new session of the provider has full access on this host, which a session that comes from another one then keeps.
func (m *Manager) StartsWithFullAccess(provider string) bool {
	return m.startMode(provider, "") == protocol.SessionModeFullAccess
}
