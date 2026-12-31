//go:build !js

package workflows

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func startSource(t *testing.T, eng *Engine, src string) protocol.WorkflowRun {
	t.Helper()
	wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func firstStepRunning(r protocol.WorkflowRun) bool { return r.Steps[0].Status == "running" }

func TestDelayStepWaitsAndCompletes(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	src := "id: delays\nsteps:\n  - id: all\n    kind: parallel\n    branches:\n"
	for i := range 40 {
		src += fmt.Sprintf("      - {id: wait%d, kind: delay, timeout_seconds: 1}\n", i)
	}
	run := startSource(t, eng, src)
	if got := w.waitFor(t, run.ID, finished); got.Status != "completed" {
		t.Fatalf("the run = %+v", got)
	}
}

func TestParallelBranchesReadEarlierResults(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	src, want := "id: branches\nsteps:\n  - {id: first, kind: shell, command: echo hi}\n  - id: all\n    kind: parallel\n    branches:\n", ""
	for i := range 16 {
		src += fmt.Sprintf(`      - id: b%[1]d
        kind: condition
        condition: "{{steps.first.exitCode}} == 0"
        then:
          - {id: b%[1]dx, kind: shell, command: "echo {{steps.first.output}}"}
          - {id: b%[1]dy, kind: shell, command: "echo {{steps.b%[1]dx.output}}%[1]d"}
`, i)
		want += fmt.Sprintf("b%[1]d: hi%[1]d\n", i)
	}
	src += "  - {id: last, kind: shell, command: \"echo {{steps.b3y.output}}\"}\n"
	run := startSource(t, eng, src)
	got := w.waitFor(t, run.ID, finished)
	if got.Status != "completed" || got.Steps[1].Output+"\n" != want || got.Steps[2].Output != "hi3" {
		t.Fatalf("the run = %+v", got)
	}
}

func TestShellStepEndsWithItsRun(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	// The sleep is a child of the shell and holds its output.
	steps := startSource(t, eng, "id: steps\nsteps:\n  - id: hang\n    kind: shell\n    timeout_seconds: 1\n    command: sleep 60; echo late\n")
	states := startSource(t, eng, "id: states\ninitial: hang\nstates:\n  hang:\n    kind: shell\n    timeout_seconds: 1\n    command: sleep 60; echo late\n    on:\n      ok: done\n")
	canceled := startSource(t, eng, "id: canceled\nsteps:\n  - id: hang\n    kind: shell\n    command: sleep 60; echo late\n")
	background := startSource(t, eng, "id: background\nsteps:\n  - id: serve\n    kind: shell\n    command: sleep 20 & echo started\n")
	w.waitFor(t, canceled.ID, firstStepRunning)
	if err := eng.Cancel(canceled.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		run    protocol.WorkflowRun
		status string
	}{{steps, "failed"}, {states, "failed"}, {canceled, "canceled"}, {background, "completed"}} {
		t.Run(c.run.WorkflowID, func(t *testing.T) {
			if got := w.waitFor(t, c.run.ID, finished); got.Status != c.status {
				t.Fatalf("the run = %+v, want %s", got, c.status)
			}
		})
	}
}

func TestStepCutShortByTheDaemonIsNotCanceled(t *testing.T) {
	st := openStore(t)
	eng, w := newTestEngine(t, st, nil)
	run := startSource(t, eng, "id: cut\nsteps:\n  - {id: wait, kind: delay, timeout_seconds: 60}\n")
	w.waitFor(t, run.ID, firstStepRunning)
	eng.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		eng.mu.Lock()
		_, active := eng.active[run.ID]
		eng.mu.Unlock()
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run did not end with its engine")
		}
	}

	next, _ := newTestEngine(t, st, nil)
	next.RecoverStepRuns()
	runs, err := st.ListWorkflowRuns(run.WorkflowID, 1)
	if err != nil || len(runs) != 1 || runs[0].Status != "failed" || runs[0].Error != errRunInterrupted.Error() {
		t.Fatalf("the run = %+v, %v", runs, err)
	}
}

// A file is refused as it is saved, not hours later when its trigger runs it.
func TestStepListIsCheckedWhenSaved(t *testing.T) {
	eng, _ := newTestEngine(t, openStore(t), nil)
	for src, want := range map[string]string{
		"steps:\n  - {id: a, kind: rocket}\n":                                                             `kind "rocket" is not one of session, bot, shell`,
		"steps:\n  - {id: a, kind: shell}\n":                                                              "a shell step needs a command",
		"steps:\n  - id: a\n    kind: shell\n    comand: make\n":                                          `line 4: there is no field "comand"`,
		"steps:\n  - {id: a, kind: session}\n":                                                            "a session step needs a prompt",
		"steps:\n  - {id: a, command: x}\n  - {id: a, command: y}\n":                                      `two steps have the ID "a"`,
		"steps:\n  - {id: a, command: x, when: \"1 == 2\"}\n":                                             "when works only in a workflow of states",
		"steps:\n  - id: p\n    kind: parallel\n    branches: [{id: g, kind: gate}]\n":                    "a gate cannot stand inside",
		"steps:\n  - id: c\n    kind: condition\n    condition: \"1\"\n    then: [{id: g, kind: moon}]\n": `kind "moon"`,
		"steps:\n  - {id: d, kind: delay, duration: soon}\n":                                              `invalid duration "soon"`,
		"cwd: app\nsteps:\n  - {id: a, command: x}\n":                                                     "has to be an absolute path",
	} {
		if _, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
}

func TestWorkflowRunsInTheFolderItsFileNames(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	own, caller := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(own, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	wf, err := eng.Save(protocol.WorkflowSpec{Cwd: caller, YAMLSource: "cwd: " + own + "\nsteps:\n  - {id: here, command: pwd -P}\n  - {id: web, command: 'pwd -P; echo $WHO', cwd: web, env: {WHO: \"${{ steps.here.exitCode }}\"}}\n"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.Run(wf.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(own)
	if err != nil {
		t.Fatal(err)
	}
	got := w.waitFor(t, run.ID, finished)
	if wf.Cwd != own || got.Steps[0].Output != real || got.Steps[1].Output != filepath.Join(real, "web")+"\n0" {
		t.Errorf("saved for %q, ran as %+v", wf.Cwd, got.Steps)
	}
	if wf, err = eng.Save(protocol.WorkflowSpec{Cwd: caller, YAMLSource: "steps:\n  - {id: a, command: pwd}\n"}); err != nil || wf.Cwd != caller {
		t.Errorf("a file without a folder runs in %q, %v", wf.Cwd, err)
	}
}

func TestStepGateTakesOnlyItsChoices(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	waiting := func(r protocol.WorkflowRun) bool { return r.PendingGate != nil }
	src := "id: release\nsteps:\n  - id: ok\n    kind: gate\n    prompt: Ship?\n    summary: All green\n    recommended: ship\n    choices: [{id: ship, label: Ship it}, {id: no, label: Reject}]\n  - {id: go, command: 'echo {{steps.ok.output}}'}\n"
	run := startSource(t, eng, src)
	gate := w.waitFor(t, run.ID, waiting).PendingGate
	if len(gate.Options) != 2 || gate.Options[0].Label != "Ship it" || gate.Summary != "All green" || gate.Recommended != "ship" {
		t.Errorf("the gate = %+v", gate)
	}
	if err := eng.ResolveGate(run.ID, "Rejct"); err == nil || !strings.Contains(err.Error(), "ship, no") {
		t.Fatalf("a mistyped choice: %v", err)
	}
	if err := eng.ResolveGate(run.ID, "ship IT"); err != nil {
		t.Fatal(err)
	}
	if got := w.waitFor(t, run.ID, finished); got.Status != "completed" || got.Steps[1].Output != "ship" {
		t.Errorf("shipped: %+v", got)
	}
	run = startSource(t, eng, src)
	w.waitFor(t, run.ID, waiting)
	if err := eng.ResolveGate(run.ID, "no"); err != nil {
		t.Fatal(err)
	}
	if got := w.waitFor(t, run.ID, finished); got.Status != "failed" || got.Steps[1].Status != "pending" {
		t.Errorf("the choice labeled Reject let it go on: %+v", got)
	}
}

func TestStepSaysThatItsTimeIsOver(t *testing.T) {
	eng, w := newTestEngine(t, openStore(t), nil)
	for _, src := range []string{
		"steps:\n  - {id: slow, command: sleep 30, timeout_seconds: 1}\n",
		"states:\n  slow: {command: sleep 30, timeout_seconds: 1}\n",
	} {
		run := startSource(t, eng, src)
		if got := w.waitFor(t, run.ID, finished); got.Status != "failed" || got.Steps[0].Error != "step timed out" {
			t.Errorf("%s: %+v", src, got)
		}
	}
}

func TestSessionStepWithoutProviderRunsTheAgentOfItsFolder(t *testing.T) {
	eng, _ := newTestEngine(t, openStore(t), nil)
	eng.SetDefaultAgent(func(cwd string) protocol.ProjectAgent {
		return protocol.ProjectAgent{Provider: "codex", Model: cwd}
	})
	for _, c := range []struct {
		step            protocol.WorkflowStep
		provider, model string
	}{
		{protocol.WorkflowStep{}, "codex", "/app"},
		{protocol.WorkflowStep{Model: "big"}, "codex", "big"},
		{protocol.WorkflowStep{Provider: "claude"}, "claude", ""},
	} {
		if p, m := eng.agentFor(c.step, "/app"); p != c.provider || m != c.model {
			t.Errorf("%+v runs %s/%s", c.step, p, m)
		}
	}
}

func TestSimpleConditionComparesNumbers(t *testing.T) {
	for expr, want := range map[string]bool{
		"0 > 0": false, "2 > 0": true, "3 < 2": false, "1 >= 1": true, "2 <= 1": false,
		"0 == 0": true, "1 != 1": false, "a > b": true, "": false,
	} {
		if evalSimpleCondition(expr) != want {
			t.Errorf("%q is %v", expr, !want)
		}
	}
}
