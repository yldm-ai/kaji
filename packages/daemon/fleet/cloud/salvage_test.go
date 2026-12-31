//go:build !js

package cloud

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var onlyThere = protocol.CloudActivity{Unsaved: []string{"commits on no remote in /home/kaji/app"}}

// salvaged lists what is in the folder with the work of destroyed nodes.
func salvaged(t *testing.T, m *Manager) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(m.o.SalvageDir, "*"))
	hidden, hiddenErr := filepath.Glob(filepath.Join(m.o.SalvageDir, ".*"))
	if err := errors.Join(err, hiddenErr); err != nil {
		t.Fatal(err)
	}
	return append(files, hidden...)
}

// TestUnsavedWorkIsCopiedBeforeTheNodeGoes: work that nobody pushed keeps an idle node for a while, not for good.
func TestUnsavedWorkIsCopiedBeforeTheNodeGoes(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		w.set(func() { w.activity, w.packed, w.fetched = onlyThere, "the work", "the work" })
		pass(29 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeReady); !strings.Contains(n.Detail, "commits on no remote") || len(salvaged(t, m)) != 0 {
			t.Fatalf("node = %+v", n)
		}
		pass(5 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 || len(w.machines) != 0 {
			t.Fatalf("left over: %+v %v", nodes, w.machines)
		}
		files := salvaged(t, m)
		if len(files) != 1 || !strings.HasPrefix(filepath.Base(files[0]), n.ID) {
			t.Fatalf("files = %v", files)
		}
		if got, err := os.ReadFile(files[0]); err != nil || string(got) != "the work" {
			t.Fatalf("copy = %q, %v", got, err)
		}
		if !w.held || w.last.Salvaged != files[0] || w.events[len(w.events)-1] != protocol.HookCloudDestroyed {
			t.Errorf("held = %v, events = %v, last = %+v", w.held, w.events, w.last)
		}
	})
}

// TestFailedCopiesAreRetriedLessAndLess: each attempt can move gigabytes, so the pause grows while the reason stays, and starts anew with another reason or after a session.
func TestFailedCopiesAreRetriedLessAndLess(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		var tries []time.Time
		w.set(func() {
			w.activity, w.packed, w.fetched, w.quiet = onlyThere, "the work", "the wokr", 1<<30
			w.onFetch = func() { tries = append(tries, time.Now()) }
		})
		check := func(name string, wait time.Duration, want ...time.Duration) {
			t.Helper()
			pass(wait)
			var got []time.Duration
			for i := 1; i < len(tries); i++ {
				got = append(got, tries[i].Sub(tries[i-1]).Round(10*time.Minute))
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: pauses = %v, want %v", name, got, want)
			}
			tries = tries[max(len(tries)-1, 0):]
		}
		const half = 30 * time.Minute
		check("the same reason", unsavedIdle+18*time.Hour, half, 2*half, 4*half, 8*half, 12*half)
		w.set(func() { w.fetched = "the work and more" })
		check("another reason", 4*time.Hour, 12*half, half, 2*half)
		// The next attempt is due when the node has been idle for long enough again.
		w.set(func() { w.quiet = 0 })
		pass(2 * time.Minute)
		w.set(func() { w.quiet = 1 << 30 })
		tries = nil
		check("after a session", unsavedIdle+2*time.Hour, half, 2*half)
		onlyNode(t, m, protocol.CloudNodeReady)
	})
}

// TestNodeStaysUntilItsWorkIsCopied: whatever goes wrong with the copy, the machine with the only original is not destroyed.
func TestNodeStaysUntilItsWorkIsCopied(t *testing.T) {
	for name, spoil := range map[string]func(w *world){
		"the node cannot pack it":   func(w *world) { w.packErr = errors.New("disk full") },
		"it arrives damaged":        func(w *world) { w.fetched = "the wokr" },
		"a part is missing":         func(w *world) { w.fetched = "the" },
		"there is more of it":       func(w *world) { w.fetched = "the work and more" },
		"a turn ran meanwhile":      func(w *world) { w.onFetch = func() { w.quiet = -5 } },
		"a file is saved meanwhile": func(w *world) { w.onFetch = func() { w.state = "other files" } },
		"work starts meanwhile":     func(w *world) { w.onFetch = func() { w.activity.Working = []string{"1 turn"} } },
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				order(t, m, protocol.CloudNodeSpec{}, "")
				w.set(func() {
					w.activity, w.packed, w.fetched, w.state, w.packedState = onlyThere, "the work", "the work", "files", "files"
					spoil(w)
				})
				pass(unsavedIdle + 3*time.Hour)
				onlyNode(t, m, protocol.CloudNodeReady)
				failures := 0
				for _, e := range w.events {
					if e == protocol.HookCloudStepFailed {
						failures++
					}
				}
				if n := onlyNode(t, m, protocol.CloudNodeReady); name != "a turn ran meanwhile" && name != "work starts meanwhile" && (n.OverdueSince == nil || time.Since(*n.OverdueSince) < 2*time.Hour || m.costOf(n.ID) == nil || *m.costOf(n.ID) <= 0 || !strings.Contains(n.Detail, "could not be copied here")) {
					t.Errorf("nobody can see that the node is kept for too long: %+v", n)
				}
				if w.destroys != 0 || w.held || failures != 1 || len(salvaged(t, m)) != 0 {
					t.Fatalf("destroys = %d, held = %v, failures = %d, files = %v", w.destroys, w.held, failures, salvaged(t, m))
				}

				// Once it works, the node goes.
				w.set(func() {
					w.activity, w.quiet, w.packErr, w.onFetch, w.fetched = onlyThere, 1<<30, nil, nil, "the work"
					w.packedState = w.state
				})
				pass(unsavedIdle + time.Hour)
				if nodes := nodesOf(t, m); len(nodes) != 0 || len(salvaged(t, m)) != 1 || !slices.Contains(w.events, protocol.HookCloudDestroyed) {
					t.Fatalf("nodes = %+v, files = %v", nodes, salvaged(t, m))
				}
			})
		})
	}
}

// TestFullNodeOfThePoolIsReplacedSooner: a node without disk space takes no work, so its unsaved work is copied after the usual idle time, and waiting work gets a new node.
func TestFullNodeOfThePoolIsReplacedSooner(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		old := poolNode(t, m)
		full := onlyThere
		full.DiskFull = true
		w.set(func() {
			w.activity, w.packed, w.fetched = full, "the work", "the work"
			w.activity.Working = []string{"1 turn"}
		})
		pass(3 * time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeReady); !strings.Contains(n.Detail, "1 turn") || !strings.Contains(n.Detail, diskFull) {
			t.Fatalf("a full node at work: %+v", n)
		}
		w.set(func() { w.activity.Working = nil })
		pass(25 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeReady); !strings.Contains(n.Detail, diskFull) || len(salvaged(t, m)) != 0 {
			t.Fatalf("it went too early: %+v", n)
		}
		pass(10 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 || len(salvaged(t, m)) != 1 {
			t.Fatalf("nodes = %+v, files = %v", nodes, salvaged(t, m))
		}
		w.set(func() { w.activity = protocol.CloudActivity{} })
		growFor(t, m, "work")
		if n := onlyNode(t, m, protocol.CloudNodeReady); n.ID == old.ID || n.Spec.DiskGB != protocol.DefaultCloudDiskGB {
			t.Fatalf("replacement = %+v", n)
		}
	})
}

// TestFullNodeOfTheUserKeepsItsTime: only the pool makes a new node by itself.
func TestFullNodeOfTheUserKeepsItsTime(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{IdleMinutes: 5}, "")
		w.set(func() {
			w.activity, w.packed, w.fetched = onlyThere, "the work", "the work"
			w.activity.DiskFull = true
		})
		pass(unsavedIdle - time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
	})
}
