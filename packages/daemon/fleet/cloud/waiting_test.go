package cloud

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNodeIsKeptForASessionThatWaits: the history of a session is only on its node, so a question has a day for its answer, and not longer.
func TestNodeIsKeptForASessionThatWaits(t *testing.T) {
	for name, activity := range map[string]protocol.CloudActivity{
		"alone":             {},
		"with unsaved work": onlyThere,
		"with a full disk":  {DiskFull: true},
	} {
		t.Run(name, func(t *testing.T) {
			poolBubble(t, func(t *testing.T, w *world, m *Manager) {
				poolNode(t, m)
				w.set(func() {
					w.packed, w.fetched = "the work", "the work"
					w.activity = protocol.CloudActivity{Working: []string{"1 running session turn"}, Waiting: []string{"Other"}}
				})
				pass(2 * time.Hour)
				if n := onlyNode(t, m, protocol.CloudNodeReady); n.WaitingSince != nil {
					t.Fatalf("a node at work counts the wait: %+v", n)
				}
				w.set(func() { w.activity = activity; w.activity.Waiting = []string{"Fix the login"} })
				pass(23 * time.Hour)
				n := onlyNode(t, m, protocol.CloudNodeReady)
				if n.WaitingSince == nil || n.OverdueSince != nil || !strings.Contains(n.Detail, "Fix the login") || len(salvaged(t, m)) != 0 {
					t.Fatalf("node = %+v", n)
				}

				// The answer starts a turn, which ends with another question.
				w.set(func() { w.activity.Working = []string{"1 running session turn"} })
				pass(5 * time.Minute)
				w.set(func() { w.activity.Working = nil })
				pass(23 * time.Hour)
				onlyNode(t, m, protocol.CloudNodeReady)
				pass(65 * time.Minute)
				if nodes := nodesOf(t, m); len(nodes) != 0 {
					t.Fatalf("nodes = %+v", nodes)
				}
				if want := len(activity.Unsaved); len(salvaged(t, m)) != want {
					t.Fatalf("files = %v, want %d", salvaged(t, m), want)
				}
			})
		})
	}
}

// TestNodeGoesOnceNobodyWaits: the usual idle time counts again when the session is archived.
func TestNodeGoesOnceNobodyWaits(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		w.set(func() { w.activity.Waiting = []string{"Fix the login"} })
		pass(3 * time.Hour)
		onlyNode(t, m, protocol.CloudNodeReady)
		w.set(func() { w.activity.Waiting = nil })
		pass(3 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}

// TestQuestionSurvivesTheBudget: a node over budget is stopped for a session that waits, and what it costs for it is a day in all.
func TestQuestionSurvivesTheBudget(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.limit("aws", 1)
		n := poolNode(t, m)
		w.set(func() { w.activity.Waiting = []string{"Fix the login"} })
		pass(5 * time.Hour)
		onlyNode(t, m, protocol.CloudNodePaused)
		w.set(func() {
			if !w.stopped[n.ID] || w.destroys != 0 {
				t.Fatalf("stopped = %v, destroys = %d", w.stopped, w.destroys)
			}
		})
		pass(10 * time.Hour)
		w.limit("aws", 100)
		pass(18 * time.Hour)
		if got := onlyNode(t, m, protocol.CloudNodeReady); got.ID != n.ID || time.Since(*got.WaitingSince) > 23*time.Hour {
			t.Fatalf("node = %+v", got)
		}
		pass(5 * time.Hour)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}
