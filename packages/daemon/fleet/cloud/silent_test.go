//go:build !js

package cloud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSilentNodeIsStartedAgain: a node that gives no answer costs as much as one that works, so it is told once and then started again, before its tasks are given up after an hour.
func TestSilentNodeIsStartedAgain(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		events := eventsOf(m)
		n := poolNode(t, m)
		pass(time.Minute)
		events()
		w.set(func() { w.callErr = errors.New("link down") })
		pass(9 * time.Minute)
		if got := events(); got != "" || w.stops != 0 {
			t.Fatalf("after 9 minutes: events = %s, %d stops", got, w.stops)
		}
		pass(5 * time.Minute)
		if got := events(); got != "step_failed(it does not answer, but its machine runs and costs money: link down)" {
			t.Fatalf("events = %s", got)
		}
		w.set(func() {
			w.onStart = func() error { w.callErr = nil; return nil }
		})
		pass(35 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if got := events(); got != "ready" || w.stops != 1 || w.stopped[n.ID] || w.destroys != 0 || w.creates != 1 {
			t.Fatalf("events = %s, %d stops, %d destroyed, %d created", got, w.stops, w.destroys, w.creates)
		}
	})
}

// TestSilentNodeThatStaysSilentRests: when starting it again does not help, its machine is off most of the time.
func TestSilentNodeThatStaysSilentRests(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		n := poolNode(t, m)
		pass(time.Minute)
		w.set(func() { w.callErr = errors.New("link down") })
		pass(6 * time.Hour)
		off := 0
		for range 180 {
			pass(time.Minute)
			if onlyNode(t, m, nodesOf(t, m)[0].Phase).Phase == protocol.CloudNodePaused {
				off++
			}
		}
		if off < 150 || w.destroys != 0 {
			t.Fatalf("off for %d of 180 minutes, %d destroyed", off, w.destroys)
		}
		w.set(func() { w.callErr = nil })
		pass(restMax + 5*time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if w.stopped[n.ID] {
			t.Fatal("it is said to be ready, but is stopped")
		}
	})
}

// TestSilentNodeIsLeftAlone: nothing is stopped while the provider does not answer either, as this computer may be offline, nor a node that the user approved.
func TestSilentNodeIsLeftAlone(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		events := eventsOf(m)
		poolNode(t, m)
		pass(time.Minute)
		events()
		w.set(func() { w.callErr, w.findErr = errors.New("offline"), errors.New("offline") })
		pass(5 * time.Hour)
		onlyNode(t, m, protocol.CloudNodeReady)
		if got := events(); got != "" || w.stops != 0 {
			t.Fatalf("events = %s, %d stops", got, w.stops)
		}
	})
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		events := eventsOf(m)
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Minute)
		events()
		w.set(func() { w.callErr = errors.New("link down") })
		pass(5 * time.Hour)
		onlyNode(t, m, protocol.CloudNodeReady)
		if got := events(); strings.Count(got, "step_failed(") != 1 || w.stops != 0 {
			t.Fatalf("events = %s, %d stops", got, w.stops)
		}
	})
}

// TestMachineStoppedOutsideKajiGoesOn: a program on the node can shut it down.
func TestMachineStoppedOutsideKajiGoesOn(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		n := poolNode(t, m)
		pass(time.Minute)
		w.set(func() {
			w.stopped[n.ID], w.callErr = true, errors.New("link down")
			w.onStart = func() error { w.callErr = nil; return nil }
		})
		pass(90 * time.Second)
		onlyNode(t, m, protocol.CloudNodePaused)
		pass(2 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if w.stopped[n.ID] || w.stops != 0 || w.destroys != 0 {
			t.Fatalf("stopped = %v, %d stops, %d destroyed", w.stopped, w.stops, w.destroys)
		}
	})
}

// TestCapHoldsForANodeThatCannotBeDestroyed: an idle node that refuses its destruction went on past the cap.
func TestCapHoldsForANodeThatCannotBeDestroyed(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		poolNode(t, m)
		pass(time.Minute)
		w.set(func() { w.activity.Working, w.holdErr = nil, errors.New("no answer") })
		w.limit("aws", 0.01)
		pass(2 * time.Minute)
		onlyNode(t, m, protocol.CloudNodePaused)
	})
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		poolNode(t, m)
		pass(time.Minute)
		events := eventsOf(m)
		w.set(func() { w.stopErr = errors.New("denied") })
		w.limit("aws", 0.01)
		pass(time.Hour)
		if got := events(); got != "step_failed(denied)" {
			t.Fatalf("events = %s", got)
		}
		w.set(func() { w.stopErr = nil })
		pass(2 * time.Minute)
		onlyNode(t, m, protocol.CloudNodePaused)
	})
}

// TestStopIsToldOnceItIsSaved: while the store cannot be written, each check stops the node again.
func TestStopIsToldOnceItIsSaved(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		poolNode(t, m)
		pass(time.Minute)
		events := eventsOf(m)
		w.set(func() { w.saveErr = errors.New("disk full") })
		w.limit("aws", 0.01)
		pass(10 * time.Minute)
		if got := events(); got != "" || w.stops < 2 {
			t.Fatalf("events = %s, %d stops", got, w.stops)
		}
		w.set(func() { w.saveErr = nil })
		pass(3 * time.Minute)
		onlyNode(t, m, protocol.CloudNodePaused)
		if got := events(); got != "paused" {
			t.Fatalf("events = %s", got)
		}
	})
}

// TestFailedNodesOfThePoolAreForgotten: a night without machines leaves no list that somebody has to clear, and the nodes that a user ordered stay.
func TestFailedNodesOfThePoolAreForgotten(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createErr = errors.New("no capacity") })
		own := order(t, m, protocol.CloudNodeSpec{}, "")
		poolNode(t, m)
		pass(time.Hour)
		if nodes := nodesOf(t, m); len(nodes) != 2 || nodes[0].Phase != protocol.CloudNodeFailed {
			t.Fatalf("nodes = %+v", nodes)
		}
		pass(22 * time.Hour)
		if nodes := nodesOf(t, m); len(nodes) != 2 {
			t.Fatalf("forgotten too early: %+v", nodes)
		}
		pass(2 * time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); n.ID != own.ID || len(w.records) != 1 {
			t.Fatalf("left = %+v, records = %v", n, w.records)
		}
	})
}
