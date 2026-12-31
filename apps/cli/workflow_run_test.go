package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A workflow works in the folder that its file names, wherever the command is typed, as its trigger runs it.
func TestCLIWorkflowRunsInItsOwnFolder(t *testing.T) {
	d := startCLIDaemon(t)
	own, here := t.TempDir(), t.TempDir()
	t.Chdir(here)
	writeTestFile(t, here, "own.yaml", "id: own\ncwd: "+own+"\nstates:\n  only: {command: pwd}\n")
	writeTestFile(t, here, "none.yaml", "id: none\nsteps:\n  - {command: pwd}\n")
	for _, id := range []string{"own", "none"} {
		if out, err := runCLI(t, "--host", d.Addr(), "workflow", "apply", filepath.Join(here, id+".yaml")); err != nil {
			t.Fatal(out, err)
		}
	}
	for args, want := range map[string]string{"own": own, "none": here, "own --cwd " + here: here} {
		run := cliJSON[protocol.WorkflowRun](t, d.Addr(), append([]string{"workflow", "run"}, strings.Fields(args)...)...)
		if !sameDir(run.Cwd, want) {
			t.Errorf("workflow run %s works in %s, want %s", args, run.Cwd, want)
		}
	}
	if out, err := runCLI(t, "--host", d.Addr(), "workflow", "ls"); err != nil || strings.Count(out, "steps=1") != 2 {
		t.Errorf("the states of a workflow are not counted:\n%s%v", out, err)
	}
}

func sameDir(a, b string) bool {
	x, errA := filepath.EvalSymlinks(a)
	y, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && x == y
}
