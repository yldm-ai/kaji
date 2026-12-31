//go:build !js

package workflows

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRunRefusesUnknownInputs starts workflows with names that they declare, only read or do not know. A mistyped name would otherwise run the workflow without the value and without a word.
func TestRunRefusesUnknownInputs(t *testing.T) {
	eng, _ := newTestEngine(t, openStore(t), nil)
	for id, src := range map[string]string{
		"declared": `
initial: a
inputs:
  version: {type: string, required: true}
  quiet: {type: boolean, default: false}
states:
  a: {kind: gate, title: "Ship ${{ inputs.version }}?", on: {approve: done}}
`,
		"steps": `
variables: {branch: main}
steps:
  - {id: a, command: "echo {{branch}} {{ title ?? 'none' }} {{steps.b.output}}"}
  - {id: b, kind: condition, condition: "{{mode}} == fast", then: [{command: "echo {{nested}}"}]}
`,
		"reads": `
initial: a
subject: {key: "pr-${{ inputs.pr }}"}
states:
  a: {kind: gate, when: "inputs.ask == 'yes' && event.name != 'x'", on: {"*": done}}
`,
		"whole": `
steps:
  - {command: "echo {{1}} {{subject.title}} ${{ inputs.pr }}"}
`,
		"none": `
steps:
  - {command: "echo 'title'"}
`,
	} {
		if _, err := eng.Save(protocol.WorkflowSpec{ID: id, YAMLSource: "id: " + id + src}); err != nil {
			t.Fatal(id, err)
		}
	}
	for _, c := range []struct {
		id, input, want string
	}{
		{"declared", "version", ""},
		{"declared", "verison", `unknown input "verison": workflow "declared" takes quiet, version`},
		{"steps", "branch", ""},
		{"steps", "title", ""},
		{"steps", "nested", ""},
		{"steps", "b", `unknown input "b": workflow "steps" takes branch, mode, nested, title`},
		{"reads", "pr", ""},
		{"reads", "ask", ""},
		{"reads", "event.name", ""},
		{"reads", "yes", `unknown input "yes": workflow "reads" takes ask, event.name, pr`},
		{"whole", "1", ""},
		{"whole", "subject.title", ""},
		{"whole", "inputs.pr", ""},
		{"whole", "2", `unknown input "2": workflow "whole" takes 1, pr`},
		{"none", "title", `unknown input "title": workflow "none" takes no inputs`},
	} {
		_, err := eng.Run(c.id, t.TempDir(), map[string]string{c.input: "true"})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s with %s: %q, want %q", c.id, c.input, got, c.want)
		}
	}
	// What an agent starts is held to the same names, also when it works for an automation.
	if _, err := eng.RunFor(protocol.AutomationByWorkflow, "none", t.TempDir(), map[string]string{"b": "1", "a": "1"}); err == nil || !strings.HasPrefix(err.Error(), `unknown inputs "a", "b"`) {
		t.Errorf("two unknown names: %v", err)
	}
	// A trigger tells of its event whether the workflow reads it or not.
	run, err := eng.RunTriggered("none", t.TempDir(), map[string]string{"webhook_event": "push"})
	if err != nil || run.Automation != protocol.AutomationByWorkflow || run.Variables["webhook_event"] != "push" {
		t.Errorf("started by its trigger: %+v, %v", run, err)
	}
}
