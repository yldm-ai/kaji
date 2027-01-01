//go:build !js

package server

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toldWait is a wait for somebody that the webhook was told of, until session.resolved says that it is over.
type toldWait struct {
	Since time.Time `json:"since"`
	// State is the one the session waited in.
	State string `json:"state"`
	// Needs has all it asked for meanwhile, without the whole requests.
	Needs []protocol.ControlNeed `json:"needs,omitempty"`
}

// has reports whether n was told as a part of w.
func (w toldWait) has(n protocol.ControlNeed) bool {
	return slices.ContainsFunc(w.Needs, func(o protocol.ControlNeed) bool {
		same := o.SessionNeed
		// A time that was read from the disk equals the one it was written from only by Equal.
		same.Since = n.Since
		return o.RequestID == n.RequestID && same == n.SessionNeed && o.Since.Equal(n.Since)
	})
}

// toldStop reports whether the webhook was told already that the session of ev stopped for all that ev says it needs.
func (h *controlHost) toldStop(ev protocol.HookEvent) bool {
	w, ok := h.told[ev.Session.ID]
	return ok && protocol.StateAsks(w.State) && len(ev.Needs) > 0 && !slices.ContainsFunc(ev.Needs, func(n protocol.ControlNeed) bool { return !w.has(n) })
}

// noteWaitLocked remembers that ev, which is being sent, tells of a session of h that waits.
func (c *controlCenter) noteWaitLocked(h *controlHost, ev protocol.HookEvent) {
	switch {
	case ev.Session == nil || !c.wants(ev.Type):
		return
	case ev.Type == protocol.HookSessionQuestion, ev.Type == protocol.HookSessionPermission:
	case ev.Type == protocol.HookSessionStuck && ev.Stuck != nil && ev.Stuck.Reason == protocol.StuckNoAnswer:
	default:
		return
	}
	w, ok := h.told[ev.Session.ID]
	if !ok {
		w.Since = ev.Time
	}
	if ev.NeedsInputSince != nil && ev.NeedsInputSince.Before(w.Since) {
		w.Since = *ev.NeedsInputSince
	}
	// session.stuck repeats a wait, and does not change what is known of it.
	if !ok || ev.Type != protocol.HookSessionStuck {
		w.State = ev.State
	}
	w.Needs = slices.Clone(w.Needs)
	for _, n := range ev.Needs {
		if !w.has(n) {
			w.Needs = append(w.Needs, protocol.ControlNeed{SessionNeed: n.SessionNeed, RequestID: n.RequestID})
		}
	}
	if h.told == nil {
		h.told = map[string]toldWait{}
	}
	h.told[ev.Session.ID] = w
	c.stateRev++
}

// waitingLocked sends session.question for the sessions of h that ask for something and that nobody here was told of. A center that takes over from another one gets no event for them.
func (c *controlCenter) waitingLocked(h *controlHost) {
	for _, s := range askingSessions(h) {
		if _, told := h.told[s.ID]; told || c.answersLocked(h, c.config(), s, time.Now()) {
			continue
		}
		c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionQuestion, Session: &s.HookSession, State: s.State, NeedsInputSince: s.AskedSince(), Needs: s.AllNeeds(), Progress: s.Progress})
	}
}

// resolvedLocked sends session.resolved when what the webhook was told of is no longer open for the session of h. It is called after every event of a session, so nothing has to look for it.
func (c *controlCenter) resolvedLocked(h *controlHost, session protocol.HookSession) {
	w, ok := h.told[session.ID]
	if !ok {
		return
	}
	s, known := h.sessions[session.ID]
	if known && (s.AskedSince() != nil || w.State == protocol.HookStateWaitingInput && s.State == w.State) {
		return
	}
	delete(h.told, session.ID)
	c.stateRev++
	state := protocol.HookStateArchived
	if known {
		session, state = s.HookSession, s.State
	}
	c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionResolved, Session: &session, State: state, PreviousState: w.State, NeedsInputSince: &w.Since, Needs: w.Needs})
}

// resolvedMeanwhileLocked is resolvedLocked for all sessions of h, whose events may be lost.
func (c *controlCenter) resolvedMeanwhileLocked(h *controlHost) {
	for _, id := range slices.SortedFunc(maps.Keys(h.told), cmp.Compare[string]) {
		c.resolvedLocked(h, protocol.HookSession{ID: id})
	}
}

// removedLocked ends the waits of h, which was removed, such as a cloud node that is destroyed: nobody can answer there any more, and no event of its sessions will say so. Whoever reads the events would otherwise take them for open. When the same daemon is followed under another address, they go on there.
func (c *controlCenter) removedLocked(h *controlHost) {
	for _, o := range c.hostsLocked() {
		if h.serverID == "" || o.serverID != h.serverID {
			continue
		}
		for id, w := range h.told {
			if _, ok := o.told[id]; !ok {
				if o.told == nil {
					o.told = map[string]toldWait{}
				}
				o.told[id] = w
			}
		}
		return
	}
	for _, id := range slices.Sorted(maps.Keys(h.told)) {
		session := protocol.HookSession{ID: id}
		if s, ok := h.sessions[id]; ok {
			session = s.HookSession
			delete(h.sessions, id)
		}
		c.resolvedLocked(h, session)
	}
}

// askedMoreLocked sends session.question for what a session asks for since last although it waited already. A permission has an event of its own, if that is sent.
func (c *controlCenter) askedMoreLocked(h *controlHost, last protocol.ControlSession, ev protocol.HookEvent) {
	if !protocol.StateAsks(ev.State) || last.State != ev.State {
		return
	}
	s := h.sessions[ev.Session.ID]
	more := newNeed(last.Progress, s.Progress) || slices.ContainsFunc(s.Requests, func(n protocol.ControlNeed) bool {
		return (n.Kind != protocol.NeedApproval || !c.wants(protocol.HookSessionPermission)) && !slices.ContainsFunc(last.Requests, func(l protocol.ControlNeed) bool { return l.RequestID == n.RequestID })
	})
	if !more || c.answersLocked(h, c.config(), s, time.Now()) {
		return
	}
	ev.Type, ev.ID, ev.Time, ev.PreviousState, ev.NeedsInputSince, ev.Needs = protocol.HookSessionQuestion, uuid.NewString(), time.Now().UTC(), "", s.NeedsInputSince, s.AllNeeds()
	c.sendLocked(h, ev)
}

// askedAtWorkLocked sends session.question for what the session of ev said since last that it needs although it works on. It does not count as waiting, so nothing else tells of it.
func (c *controlCenter) askedAtWorkLocked(h *controlHost, last protocol.ControlSession, ev protocol.HookEvent) {
	s, ok := h.sessions[ev.Session.ID]
	if !ok || protocol.StateAsks(s.State) || s.AskedSince() == nil || !newNeed(last.Progress, s.Progress) {
		return
	}
	if w, told := h.told[s.ID]; told && !slices.ContainsFunc(s.AllNeeds(), func(n protocol.ControlNeed) bool { return !w.has(n) }) {
		return
	}
	ev.Type, ev.ID, ev.PreviousState, ev.State, ev.NeedsInputSince, ev.Needs = protocol.HookSessionQuestion, uuid.NewString(), "", s.State, s.AskedSince(), s.AllNeeds()
	stops := s
	stops.State, stops.NeedsInputSince = protocol.HookStateBlocked, s.AskedSince()
	if !c.answersLocked(h, c.config(), stops, time.Now()) {
		c.sendLocked(h, ev)
	}
}

// waitingSince is since when s waits for an answer, also when it came to a stop and the webhook was told so.
func (h *controlHost) waitingSince(s protocol.ControlSession) (time.Time, bool) {
	switch s.State {
	case protocol.HookStateNeedsInput, protocol.HookStateBlocked:
		if s.NeedsInputSince != nil {
			return *s.NeedsInputSince, true
		}
	case protocol.HookStateWaiting:
		// A sign-in that waits for somebody to confirm its code.
		if s.Progress.PendingCode() != "" {
			return *s.Progress.NeedsSince(), true
		}
	case protocol.HookStateWaitingInput:
		if w, ok := h.told[s.ID]; ok && w.State == s.State {
			return w.Since, true
		}
	}
	return time.Time{}, false
}

// standingFleetWait is standingWait for the webhook of the control center, which tells of the sessions of all hosts. What a host that is away waits for is known once it is back.
func (d *Daemon) standingFleetWait(old protocol.HookEvent) (protocol.HookEvent, eventhooks.Standing) {
	if !d.followsEvents.Load() {
		return old, eventhooks.StandingUnknown
	}
	c := d.control
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.local
	if old.ServerID != h.serverID {
		if h = c.hostByServerID[old.ServerID]; h == nil {
			for _, s := range c.saved {
				if s.ServerID == old.ServerID {
					// It is not followed yet since the start.
					return old, eventhooks.StandingUnknown
				}
			}
			return old, eventhooks.StandingOver
		}
		if !c.current(h) {
			return old, eventhooks.StandingUnknown
		}
	}
	s, ok := h.sessions[old.Session.ID]
	since := s.AskedSince()
	if w := h.told[s.ID]; ok && since == nil && s.State == protocol.HookStateWaitingInput && w.State == s.State {
		since = &w.Since
	}
	if !ok || since == nil || c.answersLocked(h, c.config(), s, time.Now()) {
		return old, eventhooks.StandingOver
	}
	next := stillWaits(old, s)
	next.NeedsInputSince = since
	if c.sender.Wants(protocol.HookSessionQuestion) {
		next.Type, next.Stuck, next.PreviousState = protocol.HookSessionQuestion, nil, ""
	}
	return c.addressLocked(h, next, false), eventhooks.StandingOpen
}
