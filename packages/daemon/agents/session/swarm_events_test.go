//go:build !js

package session

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Clients read the swarms again when they are told of a change, and only then, so every change has to be told, and not before it can be read.
func TestListenersReadTheSwarmAsItIsAfterEveryChange(t *testing.T) {
	m, _, st := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	var told []protocol.SwarmEvent
	var seen []protocol.SwarmInfo
	m.Subscribe("reader", Listener{OnSwarm: func(ev protocol.SwarmEvent, stop *protocol.TurnLimit) {
		if stop != nil {
			t.Errorf("told of a budget: %+v", stop)
		}
		told, seen = append(told, ev), m.SwarmStatus()
	}})
	// after runs change and returns the swarm as the listener read it last, nil when it is over.
	after := func(what string, change func()) *protocol.SwarmInfo {
		t.Helper()
		told, seen = nil, nil
		done := make(chan struct{})
		go func() { defer close(done); change() }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the listener cannot read the swarms", what)
		}
		if len(told) == 0 {
			t.Fatalf("%s: nobody was told", what)
		}
		if len(seen) == 0 {
			return nil
		}
		return &seen[0]
	}

	var sw store.Swarm
	got := after("a new swarm", func() {
		var err error
		if sw, err = m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID, MaxWorkers: 2}, []store.SwarmTask{{Title: "a", Prompt: "p"}, {Title: "b", Prompt: "p"}}); err != nil {
			t.Error(err)
		}
	})
	if got == nil || len(got.Tasks) != 2 {
		t.Fatalf("a new swarm: %+v", got)
	}
	got = after("more tasks", func() {
		if err := m.AddSwarmTasks(sw.ID, []store.SwarmTask{{Title: "c", Prompt: "p"}, {Title: "d", Prompt: "p"}}); err != nil {
			t.Error(err)
		}
	})
	if got == nil || len(got.Tasks) != 4 {
		t.Fatalf("more tasks: %+v", got)
	}
	got = after("another number of workers", func() {
		if err := m.SetSwarmMaxWorkers(sw.ID, 5); err != nil {
			t.Error(err)
		}
	})
	if got == nil || got.MaxWorkers != 5 {
		t.Fatalf("another number of workers: %+v", got)
	}

	titles := func(sw *protocol.SwarmInfo) (out []string) {
		for _, task := range sw.Tasks {
			if task.State != protocol.SwarmStateWaiting {
				t.Errorf("task %s is %s without a worker", task.Title, task.State)
			}
			out = append(out, task.Title)
		}
		return out
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	got = after("a canceled task", func() {
		if n := m.CancelSwarmTasks(queued[:1]); n != 1 {
			t.Errorf("canceled %d tasks", n)
		}
	})
	if got == nil || !slices.Equal(titles(got), []string{"b", "c", "d"}) {
		t.Fatalf("a canceled task: %+v", got)
	}
	got = after("a task that could not start", func() { m.DropSwarmTask(queued[1], "no disk") })
	if got == nil || !slices.Equal(titles(got), []string{"c", "d"}) {
		t.Fatalf("a task that could not start: %+v", got)
	}
	got = after("a task its lead stopped", func() { m.UnsubscribeFinish(lead.ID, queued[2].ChildSessionID) })
	if got == nil || !slices.Equal(titles(got), []string{"d"}) {
		t.Fatalf("a task its lead stopped: %+v", got)
	}
	if got = after("the last task canceled", func() { m.CancelSwarmTasks(queued[3:]) }); got != nil {
		t.Fatalf("the swarm is not over: %+v", got)
	}
	for title, want := range map[string]string{"a": "queued canceled", "b": "queued failed", "c": "queued canceled", "d": "queued canceled"} {
		if kinds := eventKinds(t, st, title); kinds != want {
			t.Errorf("log of %s: %s, want %s", title, kinds, want)
		}
	}
}

// Its workers take a while to stop, on other hosts up to minutes, and until then nothing else happens.
func TestListenersHearAtOnceThatTheUserEndsASwarm(t *testing.T) {
	m, _, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID}, []store.SwarmTask{{Title: "far", Prompt: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	m.PlaceSwarmTask(queued[0].ID, SwarmWorker{Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far"}})
	m.SwarmTaskStarted(queued[0].ID)
	told := make(chan []protocol.SwarmInfo, 10)
	m.Subscribe("reader", Listener{OnSwarm: func(protocol.SwarmEvent, *protocol.TurnLimit) { told <- m.SwarmStatus() }})
	if err := m.EndSwarm(sw.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case seen := <-told:
		if len(seen) != 1 || seen[0].Budget.Stop == nil || seen[0].Budget.Stop.Kind != protocol.LimitSwarmEnded {
			t.Errorf("read as %+v", seen)
		}
	default:
		t.Error("nobody was told that the swarm is ending")
	}
}

// A task whose cancellation cannot be saved must not stay as one at work, which would never end.
func TestACanceledTaskGoesWithoutTheStore(t *testing.T) {
	m, _, st := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID}, []store.SwarmTask{{Title: "a", Prompt: "p"}, {Title: "b", Prompt: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	st.Close()
	if n := m.CancelSwarmTasks(queued[:1]); n != 1 {
		t.Errorf("canceled %d tasks", n)
	}
	if _, queued, running, _ := m.SwarmState(sw.ID); len(queued) != 1 || len(running) != 0 {
		t.Errorf("%d queued and %d at work", len(queued), len(running))
	}
}
