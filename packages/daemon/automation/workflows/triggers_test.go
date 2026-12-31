//go:build !js

package workflows

import (
	"fmt"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Two clients can save, pause or delete a workflow at the same moment. What starts it is then what the store says, and only that.
func TestWorkflowChangedTwiceAtOnceHasOneTrigger(t *testing.T) {
	spec := func(trigger string, paused bool) protocol.WorkflowSpec {
		return protocol.WorkflowSpec{ID: "job", Trigger: trigger, Paused: paused, Steps: []protocol.WorkflowStep{{ID: "ok", Kind: "gate", Prompt: "Go on?"}}}
	}
	eng, _ := newTestEngine(t, openStore(t), nil)
	check := func(round int) {
		t.Helper()
		wf, ok, err := eng.store.GetWorkflow("job")
		if err != nil {
			t.Fatal(err)
		}
		timers, hooks := 0, 0
		if ok && !wf.Paused {
			if _, isCron := cutPrefixFold(wf.Trigger, "cron:"); isCron {
				timers = 1
			} else {
				hooks = 1
			}
		}
		eng.mu.Lock()
		defer eng.mu.Unlock()
		found := 0
		for _, list := range eng.hookIndex {
			found += len(list)
		}
		if got := len(eng.cron.Entries()); got != timers || len(eng.cronJobs) != timers || found != hooks {
			t.Fatalf("round %d: %d timers of which %d are known and %d hooks start the workflow, want %d and %d", round, got, len(eng.cronJobs), found, timers, hooks)
		}
		if timers == 1 {
			minute := eng.cron.Entry(eng.cronJobs["job"]).Next.Minute()
			if want := fmt.Sprintf("cron:%d * * * *", minute); wf.Trigger != want {
				t.Fatalf("round %d: the timer is that of %q, but the workflow has %q", round, want, wf.Trigger)
			}
		}
	}
	for round := range 40 {
		var wg sync.WaitGroup
		change := func(fn func() error) {
			wg.Go(func() {
				if err := fn(); err != nil {
					t.Error(err)
				}
			})
		}
		for i := range 4 {
			change(func() error { _, err := eng.Save(spec(fmt.Sprintf("cron:%d * * * *", 10+i), false)); return err })
		}
		change(func() error { _, err := eng.Save(spec("hook:Stop", false)); return err })
		switch round % 3 {
		case 1:
			change(func() error { return eng.Pause("job") })
		case 2:
			change(func() error { return eng.Delete("job") })
		}
		wg.Wait()
		check(round)
	}
}
