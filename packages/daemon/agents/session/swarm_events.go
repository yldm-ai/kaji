//go:build !js

package session

import (
	"cmp"
	"log/slog"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NoteSwarmTask writes what happened to a task into the swarm log. Subscriptions outside a swarm have no log.
func (m *Manager) NoteSwarmTask(sub store.FinishSubscription, kind protocol.SwarmEventKind, detail string) {
	if ev, ok := m.logSwarmTask(sub, kind, detail); ok {
		m.broadcastSwarm(ev, nil)
	}
}

// logSwarmTask is NoteSwarmTask without telling the listeners, for a caller that holds the orchestration lock. ok is false for a subscription outside a swarm.
func (m *Manager) logSwarmTask(sub store.FinishSubscription, kind protocol.SwarmEventKind, detail string) (ev protocol.SwarmEvent, ok bool) {
	t := cmp.Or(sub.Queued, sub.Task)
	if t == nil {
		return protocol.SwarmEvent{}, false
	}
	ev = protocol.SwarmEvent{At: time.Now().UTC(), SwarmID: sub.GroupID, CallerSessionID: sub.CallerSessionID, TaskID: sub.ID, Title: t.Title, Kind: kind, SessionID: startedWorker(sub), Detail: detail}
	if sub.Remote != nil {
		ev.Host = sub.Remote.HostName
	}
	if err := m.store.AddSwarmEvent(ev); err != nil {
		slog.Warn("a swarm event was not saved", "err", err)
	}
	return ev, true
}

// swarmEdited tells the listeners of a change of the swarm itself, which is no entry of its log.
func (m *Manager) swarmEdited(sw store.Swarm) {
	m.broadcastSwarm(protocol.SwarmEvent{At: time.Now().UTC(), SwarmID: sw.ID, CallerSessionID: sw.CallerSessionID}, nil)
}

// broadcastSwarm tells the listeners of a change that the swarm already shows. The caller does not hold the orchestration lock.
func (m *Manager) broadcastSwarm(ev protocol.SwarmEvent, stop *protocol.TurnLimit) {
	ls := m.listenerSnap.Load()
	if ls == nil {
		return
	}
	for _, fn := range ls.onSwarm {
		fn(ev, stop)
	}
}

// startedWorker returns the session of a task's worker, or "" while its ID is only reserved.
func startedWorker(sub store.FinishSubscription) string {
	if sub.Queued != nil && !sub.Queued.Resume {
		return ""
	}
	return sub.ChildSessionID
}

// SwarmEvents reads the swarm log.
func (m *Manager) SwarmEvents(req protocol.SwarmEventsRequest) ([]protocol.SwarmEvent, error) {
	return m.store.ListSwarmEvents(req)
}
