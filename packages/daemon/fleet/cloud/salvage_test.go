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
		pass(unsavedIdle - time.Minute)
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
