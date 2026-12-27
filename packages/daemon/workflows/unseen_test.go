//go:build !js

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A failed run is unseen until the user has looked or a later run succeeds, and stays in the list of all runs behind any number of others.
func TestFailedRunsAreUnseen(t *testing.T) {
	for _, src := range []string{`
id: nightly
steps:
  - id: work
    kind: shell
    command: test -e done
`, `
id: nightly
initial: work
states:
  work:
    kind: shell
    command: test -e done
    on:
      ok:
        terminal: done
      error:
        terminal: failed
`} {
		st := openStore(t)
		eng, w := newTestEngine(t, st, nil)
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		fail := func() protocol.WorkflowRun {
			t.Helper()
			run, err := eng.Run(wf.ID, dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			return w.waitFor(t, run.ID, finished)
		}
		run := fail()
		if run.Status != "failed" || !run.Unseen {
			t.Fatalf("the failed run = %+v", run)
		}
		for i := range 40 {
			at := time.Now().Add(time.Duration(i) * time.Second)
			if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: fmt.Sprintf("wfrun-later-%d", i), WorkflowID: wf.ID, Status: "canceled", StartedAt: at, FinishedAt: &at, Steps: []protocol.WorkflowStepRun{}}); err != nil {
				t.Fatal(err)
			}
		}
		runs, err := eng.ListRuns("", 30)
		if err != nil || len(runs) != 31 || runs[30].ID != run.ID {
			t.Fatalf("%d runs, %v, want the 30 latest and the one nobody has seen", len(runs), err)
		}
		if err := eng.MarkSeen(wf.ID); err != nil {
			t.Fatal(err)
		}
		if got, _, err := st.GetWorkflowRun(run.ID); err != nil || got.Unseen || got.Status != "failed" {
			t.Fatalf("after a look: %+v, %v", got, err)
		}

		again := fail()
		if _, err := eng.Save(protocol.WorkflowSpec{ID: wf.ID, YAMLSource: "id: nightly\nsteps:\n  - id: work\n    kind: shell\n    command: \"true\"\n"}); err != nil {
			t.Fatal(err)
		}
		if good := fail(); good.Status != "completed" || good.Unseen {
			t.Fatalf("the good run = %+v", good)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if got, _, err := st.GetWorkflowRun(again.ID); err == nil && !got.Unseen {
				break
			} else if time.Now().After(deadline) {
				t.Fatalf("after a run that went well: %+v, %v", got, err)
			}
		}
	}
}
