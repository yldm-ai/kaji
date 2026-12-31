//go:build unix && !js

package workflows

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A step that prints without end keeps the start and the end of it, in both forms of a workflow, and what is usual stays whole.
func TestOutputOfAStepIsBounded(t *testing.T) {
	const long = `echo first; head -c 3000000 /dev/zero | tr '\\0' x; echo; echo last`
	for name, source := range map[string]string{
		"steps":  "id: %s\nsteps:\n  - {id: noisy, kind: shell, command: \"COMMAND\"}\n",
		"states": "id: %s\ninitial: noisy\nstates:\n  noisy:\n    kind: shell\n    command: \"COMMAND\"\n    on: {ok: done}\n",
	} {
		t.Run(name, func(t *testing.T) {
			eng, w := newTestEngine(t, openStore(t), nil)
			output := func(id, command string) string {
				run := startSource(t, eng, strings.ReplaceAll(strings.ReplaceAll(source, "%s", id), "COMMAND", command))
				got := w.waitFor(t, run.ID, finished)
				if got.Status != "completed" {
					t.Fatalf("the run = %q, %q", got.Status, got.Error)
				}
				return got.Steps[0].Output
			}
			if out := output("long", long); len(out) > stepOutputLimit || !strings.HasPrefix(out, "first\nxxx") || !strings.HasSuffix(out, "xxx\nlast") {
				t.Errorf("%d bytes were kept, from %q to %q", len(out), out[:10], out[len(out)-10:])
			}
			if out := output("usual", `head -c 200000 /dev/zero | tr '\\0' x`); out != strings.Repeat("x", 200000) {
				t.Errorf("%d bytes of 200000 were kept", len(out))
			}
		})
	}
}

// What the steps of all runs of a list printed shares one budget, also in runs that were saved when nothing was cut.
func TestRunsForClientsStayWithinTheirBudget(t *testing.T) {
	long := "first" + strings.Repeat("x", 3<<20) + "last"
	runs := []protocol.WorkflowRun{
		{ID: "a", Steps: []protocol.WorkflowStepRun{{StepID: "1", Output: long}, {StepID: "2", Output: "short"}, {StepID: "3"}}},
		{ID: "b", Steps: []protocol.WorkflowStepRun{{StepID: "1", Output: long}}},
	}
	for name, tc := range map[string]struct {
		got    []protocol.WorkflowRun
		budget int
	}{
		"list":   {ForList(runs), listOutputBudget},
		"update": {[]protocol.WorkflowRun{ForUpdate(runs[0]), ForUpdate(runs[1])}, 2 * updateOutputBudget},
	} {
		total := 0
		for _, run := range tc.got {
			for _, step := range run.Steps {
				total += len(step.Output)
			}
			if out := run.Steps[0].Output; !strings.HasPrefix(out, "firstx") || !strings.HasSuffix(out, "xlast") {
				t.Errorf("%s: the output of run %s lost its start or its end", name, run.ID)
			}
		}
		if total > tc.budget {
			t.Errorf("%s: %d bytes are more than %d", name, total, tc.budget)
		}
		if tc.got[0].Steps[1].Output != "short" || tc.got[0].Steps[2].Output != "" {
			t.Errorf("%s: the short outputs are %q and %q", name, tc.got[0].Steps[1].Output, tc.got[0].Steps[2].Output)
		}
	}
	if runs[0].Steps[0].Output != long || runs[1].Steps[0].Output != long {
		t.Error("the runs of the caller changed")
	}
}
