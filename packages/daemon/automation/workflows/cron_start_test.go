//go:build !js

package workflows

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func fireCron(eng *Engine, workflowID string) {
	eng.mu.Lock()
	job := eng.cron.Entry(eng.cronJobs[workflowID]).Job
	eng.mu.Unlock()
	job.Run()
}

// A cron trigger that fires while the run it started before still waits starts no second one, and the history says so once.
func TestCronDoesNotOverlapItsOwnRun(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: hourly
trigger: "cron:0 * * * *"
steps:
  - id: ok
    kind: gate
    prompt: Go on?
`})
	if err != nil {
		t.Fatal(err)
	}
	fireCron(eng, wf.ID)
	runs, err := eng.ListRuns(wf.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	first := runs[0].ID
	w.waitFor(t, first, func(r protocol.WorkflowRun) bool { return r.Status == "waiting_gate" })
	fireCron(eng, wf.ID)
	fireCron(eng, wf.ID)
	runs, err = eng.ListRuns(wf.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("%d entries after two skipped starts, %v", len(runs), err)
	}
	if skipped := runs[0]; skipped.Status != "skipped" || skipped.Skips != 2 || skipped.FinishedAt == nil || !strings.Contains(skipped.Error, "waits for an approval") {
		t.Fatalf("skipped = %+v", skipped)
	}

	// Once the run is over the next start is a run again.
	if err := eng.Cancel(first); err != nil {
		t.Fatal(err)
	}
	w.waitFor(t, first, finished)
	fireCron(eng, wf.ID)
	if runs, _ := eng.ListRuns(wf.ID, 10); len(runs) != 3 || runs[0].Status == "skipped" {
		t.Fatalf("runs after the first was canceled = %+v", runs)
	}
}

// A start of a cron trigger that fails leaves its reason in the history.
func TestFailedCronStartIsInTheHistory(t *testing.T) {
	eng, _ := newTestEngine(t, openStore(t), nil)
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: `
id: nightly
trigger: "cron:0 3 * * *"
inputs:
  target: {type: string, required: true}
steps:
  - id: ok
    kind: gate
    prompt: Go on?
`})
	if err != nil {
		t.Fatal(err)
	}
	fireCron(eng, wf.ID)
	runs, err := eng.ListRuns(wf.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != "failed" || !strings.Contains(runs[0].Error, "target") {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
}

// A paused workflow has no timer, also after a restart, until it is saved without the pause. An edit of its YAML keeps it paused.
func TestPausedWorkflowHasNoTimer(t *testing.T) {
	st := openStore(t)
	eng, _ := newTestEngine(t, st, nil)
	timer := func(e *Engine, want bool) {
		t.Helper()
		e.mu.Lock()
		defer e.mu.Unlock()
		if _, ok := e.cronJobs["hourly"]; ok != want {
			t.Fatalf("timer %v, want %v", ok, want)
		}
	}
	source := `
id: hourly
trigger: "cron:0 * * * *"
steps:
  - id: ok
    kind: gate
    prompt: Go on?
`
	if _, err := eng.Save(protocol.WorkflowSpec{YAMLSource: source}); err != nil {
		t.Fatal(err)
	}
	timer(eng, true)
	if err := eng.Pause("hourly"); err != nil {
		t.Fatal(err)
	}
	timer(eng, false)
	eng.ReloadCronTriggers()
	timer(eng, false)
	eng.cronStart("hourly", "")
	if runs, err := eng.ListRuns("hourly", 10); err != nil || len(runs) != 0 {
		t.Fatalf("a paused workflow has %d runs, %v", len(runs), err)
	}
	wf, err := eng.Save(protocol.WorkflowSpec{ID: "hourly", YAMLSource: source, Paused: true})
	if err != nil || !wf.Paused {
		t.Fatalf("after an edit: paused %v, %v", wf.Paused, err)
	}
	timer(eng, false)
	wf.Paused = false
	if _, err := eng.Save(wf); err != nil {
		t.Fatal(err)
	}
	timer(eng, true)
}
