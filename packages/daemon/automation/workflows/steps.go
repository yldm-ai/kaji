//go:build !js

package workflows

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// stepKinds are the kinds of a step list. A gate stands only in the list itself, because a run waits at one gate at a time.
var stepKinds = []string{"session", "bot", "shell", "condition", "parallel", "delay", "gate"}

// normalizeSteps fills the IDs, names and kinds of a step list and refuses what could only fail, or do nothing, once it runs. Steps inside others may share an ID, so that a later step reads whichever of two branches ran.
func normalizeSteps(steps []protocol.WorkflowStep) error {
	seen := make(map[string]bool, len(steps))
	for i := range steps {
		if err := normalizeStep(&steps[i], fmt.Sprintf("step_%d", i+1), false); err != nil {
			return err
		}
		if seen[steps[i].ID] {
			return fmt.Errorf("two steps have the ID %q", steps[i].ID)
		}
		seen[steps[i].ID] = true
	}
	return nil
}

func normalizeStep(st *protocol.WorkflowStep, defaultID string, nested bool) error {
	st.ID = cmp.Or(st.ID, defaultID)
	st.Name = cmp.Or(st.Name, st.ID)
	if st.Kind == "" {
		st.Kind = "session"
		if st.Command != "" {
			st.Kind = "shell"
		}
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("step %s: "+format, append([]any{st.ID}, args...)...)
	}
	for _, f := range []struct {
		name string
		set  bool
	}{{"on", len(st.On) > 0}, {"when", st.When != ""}, {"max_loops", st.MaxLoops > 0}, {"until", st.Until != ""}, {"max_runtime", st.MaxRuntime != ""}, {"target", st.Target != nil}, {"outputs", len(st.Outputs) > 0}, {"auto_archive", st.AutoArchive}} {
		if f.set {
			return refuse("%s works only in a workflow of states", f.name)
		}
	}
	switch st.Kind {
	case "session", "bot":
		if strings.TrimSpace(st.Prompt) == "" {
			return refuse("a %s step needs a prompt", st.Kind)
		}
	case "shell":
		if strings.TrimSpace(st.Command) == "" {
			return refuse("a shell step needs a command")
		}
	case "condition":
		if strings.TrimSpace(st.Condition) == "" {
			return refuse("a condition step needs a condition")
		}
		if len(st.Then)+len(st.Else) == 0 {
			return refuse("a condition step needs steps under then or else")
		}
	case "parallel":
		if len(st.Branches) == 0 {
			return refuse("a parallel step needs steps under branches")
		}
	case "delay":
		if st.Duration != "" {
			if _, err := protocol.ParseDuration(st.Duration); err != nil {
				return refuse("duration: %w", err)
			}
		}
	case "gate":
		if nested {
			return refuse("a gate cannot stand inside a condition or parallel step")
		}
		if _, ok := matchGateChoice(st.Choices, st.Recommended); st.Recommended != "" && !ok {
			return refuse("the recommended choice %q is not one of its choices", st.Recommended)
		}
	default:
		return refuse("kind %q is not one of %s", st.Kind, strings.Join(stepKinds, ", "))
	}
	for _, list := range [][]protocol.WorkflowStep{st.Then, st.Else, st.Branches} {
		for i := range list {
			if err := normalizeStep(&list[i], fmt.Sprintf("%s_%d", st.ID, i+1), true); err != nil {
				return err
			}
		}
	}
	return nil
}

// delayOf is how long a delay step waits: its duration, else the seconds that older workflows give as timeout_seconds, else one second.
func delayOf(step protocol.WorkflowStep) time.Duration {
	if d, err := protocol.ParseDuration(step.Duration); err == nil && d > 0 {
		return d
	}
	return time.Duration(max(step.TimeoutS, 1)) * time.Second
}

// timedOut words the end of a step's time limit as such, and keeps every other end of its context.
func timedOut(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errStepTimeout
	}
	return err
}

// SetDefaultAgent installs what a session step without a provider runs: the agent of the project that holds its folder, else that of the host.
func (e *Engine) SetDefaultAgent(resolve func(cwd string) protocol.ProjectAgent) {
	e.mu.Lock()
	e.defaultAgent = resolve
	e.mu.Unlock()
}

// agentFor is the provider and the model of a session step. A step that names only a model runs it with the default provider.
func (e *Engine) agentFor(step protocol.WorkflowStep, cwd string) (provider, model string) {
	if step.Provider != "" {
		return step.Provider, step.Model
	}
	e.mu.Lock()
	resolve := e.defaultAgent
	e.mu.Unlock()
	if resolve == nil {
		return "", step.Model
	}
	agent := resolve(cwd)
	return agent.Provider, cmp.Or(step.Model, agent.Model)
}

// workflowDir is the folder that a workflow runs in. It is absolute, because the daemon's own directory means nothing to its author.
func workflowDir(dir string) (string, error) {
	if dir = strings.TrimSpace(dir); dir == "" {
		return "", nil
	}
	dir = expandHome(dir)
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("the cwd %q of the workflow has to be an absolute path", dir)
	}
	return dir, nil
}

// inDir is the folder of a step: base, or dir, which starts at base when it is relative.
func inDir(base, dir string) string {
	if dir == "" {
		return base
	}
	if dir = expandHome(dir); filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(base, dir)
}

func expandHome(dir string) string {
	if dir != "~" && !strings.HasPrefix(dir, "~/") {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return dir
	}
	return filepath.Join(home, dir[1:])
}

var unknownFieldRe = regexp.MustCompile(`line (\d+): field (.+) not found in type `)

// unknownField names the first field of a workflow file that no workflow has, such as a mistyped one, which would otherwise be left out without a word. Whatever else is wrong with the file has been found before.
func unknownField(src string) error {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(src)))
	dec.KnownFields(true)
	var wf protocol.WorkflowSpec
	err := dec.Decode(&wf)
	if err == nil {
		return nil
	}
	if m := unknownFieldRe.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("parse workflow yaml: line %s: there is no field %q", m[1], m[2])
	}
	return nil
}

// endsRun reports whether a gate's choice of this name ends a workflow of steps, which has no transitions to say what follows a refusal.
func endsRun(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "reject", "deny", "cancel", "abort":
		return true
	}
	return false
}
