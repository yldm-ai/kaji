//go:build unix && !js

package workflows

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Whatever a value holds, the shell only ever sees it as a value, however the command quotes it.
func TestShellNeverRunsAValue(t *testing.T) {
	t.Parallel()
	// sh is bash or dash, which differ in what they evaluate.
	shells := []string{"sh"}
	if _, err := exec.LookPath("dash"); err == nil {
		shells = append(shells, "dash")
	}
	values := []string{
		"plain", "O'Brien \"Bo\"", "'; touch planted; '", "\"; touch planted; \"", "$(touch planted)", "`touch planted`", "x; touch planted", "x\ntouch planted\n", "\\", "a[$(touch planted)]",
		"'\"$(touch planted)\"'", "}; touch planted; {", "x\nEND\ntouch planted\n",
	}
	run := func(t *testing.T, shell, command, value string) (string, error) {
		t.Helper()
		dir := t.TempDir()
		text, env, err := renderShell(command, &evalContext{vars: map[string]string{"v": value, "webhook_v": value}})
		if err != nil {
			return "", err
		}
		cmd := exec.Command(shell, "-c", text)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if _, statErr := os.Stat(filepath.Join(dir, "planted")); statErr == nil {
			t.Errorf("%s ran the value %q in %q", shell, value, command)
		}
		return string(out), err
	}
	for _, shell := range shells {
		for _, value := range values {
			for command, want := range map[string]string{
				`printf %s '{{v}}'`:                 value,
				`printf %s "{{v}}"`:                 value,
				`printf %s {{webhook_v}}`:           value,
				`printf %s '{"a":"{{v}}"}'`:         `{"a":"` + value + `"}`,
				`printf %s "$(printf %s '{{v}}')x"`: strings.TrimRight(value, "\n") + "x",
				`x={{v}}; printf %s "$x"`:           value,
				`printf %s "${none:-{{v}}}"`:        value,
				"cat <<END\n{{v}}\nEND":             value + "\n",
				"# {{v}}\nprintf ok":                "ok",
			} {
				if got, err := run(t, shell, command, value); err != nil || got != want {
					t.Errorf("%s: %q with %q printed %q (%v), want %q", shell, command, value, got, err, want)
				}
			}
			// Without quotes the shell splits a value, and in a quoted text or a calculation it may be refused.
			_, _ = run(t, shell, "printf '%s,' {{v}}", value)
			_, _ = run(t, shell, "cat <<'END'\n{{v}}\nEND", value)
			_, _ = run(t, shell, "cat <<\"END\"\nx {{v}}\nEND", value)
			for _, command := range []string{"echo $(({{v}} + 1))", `echo $(("{{v}}" + 1))`, "a=(1 2); echo ${a[{{v}}]}", "[[ {{v}} -gt 1 ]]", "[[ -v {{v}} ]]", "let x={{v}}", "echo ${{{v}}}", "{{v}}=1"} {
				_, _ = run(t, shell, command, value)
			}
		}
	}
	if got, err := run(t, "sh", "for f in {{v}}; do printf '%s,' $f; done; echo $(({{webhook_v}}0 + 1))", "4"); err != nil || got != "4,41\n" {
		t.Errorf("a loop and a sum = %q, %v", got, err)
	}
	if got, err := run(t, "sh", "printf '%s,' {{v}}", "-v -run Test"); err != nil || got != "-v,-run,Test," {
		t.Errorf("options in a variable = %q, %v", got, err)
	}
	if got, err := run(t, "sh", "cat <<'END'\n$HOME {{v}}\nEND", "it's"); err != nil || got != "$HOME it's\n" {
		t.Errorf("a quoted text = %q, %v", got, err)
	}
}

func TestRenderShellRefusals(t *testing.T) {
	c := &evalContext{vars: map[string]string{"v": "x\nEND\ny"}}
	for command, want := range map[string]string{
		"echo $(({{v}}))":         "whole number",
		"cat <<'END'\n{{v}}\nEND": "ends the text",
		"echo ${{{v}}}":           "",
		"echo '{{v}}":             "cannot be read",
	} {
		_, env, err := renderShell(command, c)
		if want == "" {
			if err == nil && slices.Contains(env, "") {
				t.Errorf("%q has an empty variable", command)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", command, err, want)
		}
	}
	// The line that ends a text may come from several values, or from a value and what stands beside it.
	c = &evalContext{vars: map[string]string{"a": "EN", "b": "D\ny", "line": "x\n", "none": ""}}
	for _, command := range []string{"cat <<'END'\n{{a}}{{b}}\nEND", "cat <<'END'\n{{a}}D\nEND", "cat <<'END'\n{{line}}END\nEND", "cat <<-\"END\"\n\t{{none}}{{a}}{{b}}\nEND"} {
		if text, _, err := renderShell(command, c); err == nil || !strings.Contains(err.Error(), "ends the text") {
			t.Errorf("%q = %q, %v", command, text, err)
		}
	}
	if text, _, err := renderShell("cat <<'END'\n{{a}}\nEND", c); err != nil || text != "cat <<'END'\nEN\nEND" {
		t.Errorf("a text with a part of its delimiter = %q, %v", text, err)
	}
	if text, env, err := renderShell("echo {{", c); text != "echo {{" || env != nil || err != nil {
		t.Errorf("a command without a template = %q %v %v", text, env, err)
	}
}
