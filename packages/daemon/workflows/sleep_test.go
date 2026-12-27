//go:build !js

package workflows

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A Go timer stands still while the computer sleeps. A wait whose time passed meanwhile ends when the computer is awake again, and one whose time did not come goes on.
func TestWaitThatEndedDuringSleepGoesOn(t *testing.T) {
	for name, src := range map[string]string{
		"state": "id: nap\ninitial: nap\nstates:\n  nap:\n    kind: sleep\n    duration: 1h\n    on:\n      ok: finish\n  finish:\n    command: \"echo rested\"\n    on:\n      ok:\n        terminal: done\n",
		"step":  "id: nap\nsteps:\n  - {id: nap, kind: delay, timeout_seconds: 3600}\n",
	} {
		t.Run(name, func(t *testing.T) {
			eng, w := newTestEngine(t, openStore(t), nil)
			run := startSource(t, eng, src)
			w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool {
				return r.WakeAt != nil || name == "step" && firstStepRunning(r)
			})
			time.Sleep(200 * time.Millisecond)
			eng.reconcileCron(time.Now().Add(30*time.Minute).Round(0), true)
			time.Sleep(200 * time.Millisecond)
			w.mu.Lock()
			last := w.history[len(w.history)-1]
			w.mu.Unlock()
			if finished(last) {
				t.Fatalf("the wait of an hour ended after half of it: %+v", last)
			}
			eng.reconcileCron(time.Now().Add(2*time.Hour).Round(0), true)
			if got := w.waitFor(t, run.ID, finished); got.Status != "completed" {
				t.Fatalf("the run ended as %q: %s", got.Status, got.Error)
			}
		})
	}
}
