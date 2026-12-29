//go:build !js

package session

import (
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workers that end at the same moment: the last one sends the message for all of them and deletes the group, so what the others save must not come after it.
func TestWorkersThatEndTogetherLeaveNothingBehind(t *testing.T) {
	m, _, st := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	const workers = 4
	for round := range 60 {
		tasks := make([]store.SwarmTask, workers)
		for i := range tasks {
			tasks[i] = store.SwarmTask{Title: "t", Prompt: "do it"}
		}
		sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID}, tasks)
		if err != nil {
			t.Fatal(err)
		}
		_, queued, _, _ := m.SwarmState(sw.ID)
		if len(queued) != workers {
			t.Fatalf("%d of %d tasks are queued", len(queued), workers)
		}
		var ends sync.WaitGroup
		for _, sub := range queued {
			ends.Go(func() {
				m.endSubscription(sub, protocol.SessionSnapshot{ID: sub.ChildSessionID}, finishNotice{reason: "finished", event: protocol.SessionNotificationFinished}, "")
				if !m.swarmGone(sw.ID) {
					return
				}
				// Whoever finds the group gone finds the end of every task in the log.
				events, err := st.ListSwarmEvents(protocol.SwarmEventsRequest{Limit: 2 * workers})
				finished := 0
				for _, e := range events {
					if e.SwarmID == sw.ID && e.Kind == protocol.SwarmTaskFinished {
						finished++
					}
				}
				if err != nil || finished != workers {
					t.Errorf("round %d: the group is gone with %d of %d ends in the log (%v)", round, finished, workers, err)
				}
			})
		}
		ends.Wait()
		if left, err := st.ListFinishSubscriptions(); err != nil || len(left) != 0 {
			t.Fatalf("round %d: %d subscriptions came back after the message (%v)", round, len(left), err)
		}
	}
}

func (m *Manager) swarmGone(id string) bool {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	_, known := m.orch.swarms[id]
	return !known
}
