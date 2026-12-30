//go:build !js

package session

import (
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// has reports whether ref is a subagent on another host that a session of this one started.
func (e *elsewhere) has(ref string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.subs[ref]
	return ok
}

// FollowElsewhere has callerID hear of the end of the work it gave its subagent ref on another host, as SubscribeFinish does for one here. watchRemote asks that host, also after a restart of this daemon. It is called once the host has the work, so an end it reads is never one from before. A session that is not the lead's subagent is not followed, and neither is one whose lead was stopped.
func (m *Manager) FollowElsewhere(callerID, ref string) {
	m.elsewhere.mu.Lock()
	child, ok := m.elsewhere.subs[ref]
	m.elsewhere.mu.Unlock()
	if !ok || callerID == "" || child.LeadSessionID != callerID || child.StopWantedAt != nil || m.starterStopped(callerID, child.Operation) {
		return
	}
	sub := store.FinishSubscription{
		ID:              "fs-" + uuid.NewString()[:8],
		CallerSessionID: callerID,
		ChildSessionID:  ref,
		Remote:          &store.RemoteChild{ServerID: child.ServerID, HostName: child.HostName, SessionID: child.SessionID, Title: child.Title},
		CreatedAt:       time.Now().UTC(),
	}
	m.orch.mu.Lock()
	var old []string
	for _, id := range m.orch.subsByChild[ref] {
		if cur := m.orch.subs[id]; cur.CallerSessionID == callerID {
			if cur.GroupID != "" {
				// The message about its swarm tells of it.
				m.orch.mu.Unlock()
				return
			}
			old = append(old, id)
			// What it was told about still waits for an answer.
			sub.ToldPermissions = cur.ToldPermissions
		}
	}
	// A new one takes the place of the last, whose open question may be answered with the end of the work before.
	for _, id := range old {
		m.orch.deleteSubLocked(id)
	}
	m.orch.putSubLocked(sub)
	m.orch.mu.Unlock()
	for _, id := range old {
		_ = m.store.DeleteFinishSubscription(id)
	}
	_ = m.store.SaveFinishSubscription(sub)
	m.followRemote(sub)
}

// FollowsElsewhere reports whether callerID is to hear of the end of its subagent ref by itself, not in the message about a swarm.
func (m *Manager) FollowsElsewhere(callerID, ref string) bool {
	return slices.ContainsFunc(m.FinishSubscriptions(callerID), func(sub store.FinishSubscription) bool {
		return sub.ChildSessionID == ref && sub.Remote != nil && !sub.Done && sub.GroupID == ""
	})
}

// unfollowElsewhere ends what callerID would hear about its subagent ref, except in the message about a swarm.
func (m *Manager) unfollowElsewhere(callerID, ref string) {
	for _, sub := range m.FinishSubscriptions(callerID) {
		if sub.ChildSessionID == ref && sub.Remote != nil && !sub.Done && !m.isSwarm(sub.GroupID) {
			m.dropSubscription(sub.ID)
		}
	}
}

// WaitedElsewhere notes that callerID got res from its own wait for the session ref on another host, so it is not told again about that end. turnID is the turn in which it began to wait: a caller whose turn is over never saw the result and still gets the message.
func (m *Manager) WaitedElsewhere(callerID, turnID, ref string, res protocol.WaitForFinishResponse) {
	if now, ok := m.Get(callerID); !ok || turnID == "" || now.ActiveTurnID != turnID || res.TimedOut || res.Canceled {
		return
	}
	if res.TurnID != "" {
		m.markTurnReported(ref, callerID, res.TurnID)
		m.withdrawTurnNotice(callerID, ref, res.TurnID)
		return
	}
	// An older daemon does not name the turn.
	if protocol.SessionWorking(res.Session) || len(res.Session.QueuedMessages) > 0 {
		return
	}
	m.unfollowElsewhere(callerID, ref)
	m.withdrawNotice(callerID, ref, func(src protocol.SessionMessageSource) bool { return src.TurnID == "" && src.RequestID == "" })
}

// FollowPlaced has callerID hear of the end of a session of this host that was started for it with its first prompt. That may have ended by now, or wait for a permission.
func (m *Manager) FollowPlaced(callerID, childID string) {
	id := m.SubscribeFinish(callerID, childID)
	child, ok := m.Get(childID)
	if id == "" || !ok {
		return
	}
	for _, p := range child.PendingPermissions {
		m.notifyFinishPermission(child, p)
	}
	if protocol.SessionWorking(child) || len(child.QueuedMessages) > 0 || child.LastSequence == 0 {
		return
	}
	subs := m.subsForChild(childID)
	i := slices.IndexFunc(subs, func(s store.FinishSubscription) bool { return s.ID == id })
	if i < 0 {
		return
	}
	if child.Status == protocol.SessionStatusError && child.UsageLimit.WaitingForReset() {
		m.followToReset(subs[i], child, "")
		return
	}
	n := finishNotice{reason: "finished", event: protocol.SessionNotificationFinished}
	if child.Status == protocol.SessionStatusError {
		n = finishNotice{reason: "errored", event: protocol.SessionNotificationErrored}
	}
	m.endSubscription(subs[i], child, n, "")
}
