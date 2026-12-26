//go:build unix && !js

package workflows

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A variable or what an earlier step printed can hold anything.
func TestShellStepsTakeValuesAsValues(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng := NewEngine(st, nil, func(protocol.WorkflowRun) {})
	defer eng.Close()
	const value = `'; touch planted; echo '`
	for name, source := range map[string]string{
		"steps": `
name: steps
steps:
  - {id: note, kind: shell, command: "printf %s \"$NOTE\""}
  - {id: ship, kind: shell, command: "printf %s '{{title}}{{steps.note.output}}'"}
`,
		"states": `
name: states
initial: note
inputs:
  title: {type: string}
states:
  note: {kind: shell, command: "printf %s \"$NOTE\"", on: {ok: ship}}
  ship: {kind: shell, command: "printf %s '{{title}}{{steps.note.output}}'", on: {ok: done}}
`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("NOTE", value)
			dir := t.TempDir()
			wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: source})
			if err != nil {
				t.Fatal(err)
			}
			run, err := eng.Run(wf.ID, dir, map[string]string{"title": value})
			if err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(20 * time.Second); run.Status != "completed" && run.Status != "failed"; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("the run did not end: %+v", run)
				}
				runs, err := eng.ListRuns(wf.ID, 1)
				if err != nil || len(runs) != 1 {
					t.Fatalf("runs = %+v, %v", runs, err)
				}
				run = runs[0]
			}
			if _, err := os.Stat(filepath.Join(dir, "planted")); err == nil {
				t.Error("a value ran as a command")
			}
			if last := run.Steps[len(run.Steps)-1]; run.Status != "completed" || last.Output != value+value {
				t.Errorf("the last step printed %q, run %s %s", last.Output, run.Status, run.Error)
			}
		})
	}
}
