//go:build !js && !windows

package toolhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/toolaction"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func before(tools, command string) protocol.ToolHook {
	return protocol.ToolHook{ID: "h", When: protocol.ToolHookBefore, Tools: tools, Command: command}
}

func TestToolsThatAHookCovers(t *testing.T) {
	shell := toolaction.Action{Kind: toolaction.KindShell, Tool: "exec_command"}
	edit := toolaction.Action{Kind: toolaction.KindEdit, Tool: "apply_patch"}
	mcp := toolaction.Action{Kind: toolaction.KindOther, Tool: "mcp__github__create_issue"}
	read := toolaction.Action{Kind: toolaction.KindRead, Tool: "Read"}
	for _, c := range []struct {
		tools string
		act   toolaction.Action
		want  bool
	}{
		{"", shell, true}, {" ", mcp, true}, {"*", read, true},
		{"Bash", shell, true}, {"Bash", edit, false}, {"Bash", mcp, false},
		{"Edit|Write", edit, true}, {"Edit | Write", shell, false}, {"MultiEdit", edit, true},
		{"mcp__github__*", mcp, true}, {"mcp__*", mcp, true}, {"mcp__gitlab__*", mcp, false}, {"github/*", mcp, false},
		{"read", read, true}, {"Grep", read, false},
		{"[", read, false}, {"|", read, false},
	} {
		if got := matches(c.tools, c.act); got != c.want {
			t.Errorf("%q covers %s %q: %v", c.tools, c.act.Kind, c.act.Tool, got)
		}
	}
}

func TestACommandGetsTheCallAndRefusesIt(t *testing.T) {
	dir := t.TempDir()
	call := Call{SessionID: "se-1", Provider: "claude", Cwd: dir, CallID: "c1", Tool: "Edit", Input: map[string]any{"file_path": "a b.go", "new_string": "x"}, Env: map[string]string{"GIVEN": "yes"}}
	res := Run(t.Context(), []protocol.ToolHook{
		before("Bash", "touch wrong"),
		{ID: "off", When: protocol.ToolHookBefore, Command: "touch wrong", Disabled: true},
		{ID: "after", When: protocol.ToolHookAfter, Command: "touch wrong"},
		before("Edit", `cat > in.json; printf '%s|%s|%s' "$KAJI_FILE" "$KAJI_TOOL_KIND" "$GIVEN" > env; echo "not this file" >&2; exit 2`),
		before("", "touch wrong"),
	}, protocol.ToolHookBefore, call)
	if !res.Blocked || res.Message != "not this file" || len(res.Problems) != 0 {
		t.Fatalf("got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "wrong")); err == nil {
		t.Error("a command ran that does not cover the call, or after the one that refused it")
	}
	if env, _ := os.ReadFile(filepath.Join(dir, "env")); string(env) != filepath.Join(dir, "a b.go")+"|edit|yes" {
		t.Errorf("environment %q", env)
	}
	var in map[string]any
	raw, _ := os.ReadFile(filepath.Join(dir, "in.json"))
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatalf("%v in %q", err, raw)
	}
	if in["hook_event_name"] != "PreToolUse" || in["tool_name"] != "Edit" || in["session_id"] != "se-1" || in["tool_input"].(map[string]any)["new_string"] != "x" || in["files"].([]any)[0] != filepath.Join(dir, "a b.go") {
		t.Errorf("input %s", raw)
	}
}

func TestCommandsAfterAToolAllRun(t *testing.T) {
	dir := t.TempDir()
	after := func(command string) protocol.ToolHook {
		return protocol.ToolHook{When: protocol.ToolHookAfter, Command: command}
	}
	res := Run(t.Context(), []protocol.ToolHook{after("echo one >&2; exit 2"), after("echo broken >&2; exit 1"), after("no-such-command-here"), after(`grep -q '"tool_response":"ok"' && echo two >&2 && exit 2`)}, protocol.ToolHookAfter, Call{Cwd: dir, Tool: "Bash", Output: "ok"})
	if !res.Blocked || res.Message != "one\ntwo" || len(res.Problems) != 2 || !strings.Contains(res.Problems[0], "exit status 1: broken") {
		t.Fatalf("got %+v", res)
	}
}

func TestACommandThatHangsIsStopped(t *testing.T) {
	h := before("", "sleep 60 & sleep 60")
	h.TimeoutSec = 1
	began := time.Now()
	res := Run(t.Context(), []protocol.ToolHook{h}, protocol.ToolHookBefore, Call{Cwd: t.TempDir(), Tool: "Bash"})
	if !res.Blocked || !strings.Contains(res.Message, "longer than 1s") || time.Since(began) > 20*time.Second {
		t.Fatalf("after %s: %+v", time.Since(began), res)
	}
	h.When = protocol.ToolHookAfter
	if res := Run(t.Context(), []protocol.ToolHook{h}, protocol.ToolHookAfter, Call{Cwd: t.TempDir(), Tool: "Bash"}); res.Blocked || len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "longer than 1s") {
		t.Fatalf("after a tool: %+v", res)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if res := Run(ctx, []protocol.ToolHook{before("", "sleep 60")}, protocol.ToolHookBefore, Call{Cwd: t.TempDir(), Tool: "Bash"}); res.Blocked || len(res.Problems) != 0 {
		t.Fatalf("a stopped turn: %+v", res)
	}
}

func TestCodexAsksThroughTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hooks.json")
	raw, _ := json.Marshal(CodexSession{SessionID: "se-1", Provider: "codex", Hooks: []protocol.ToolHook{before("Edit", `echo "$KAJI_FILES" >&2; exit 2`), before("Bash", "exit 7")}})
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := Sum(raw)
	ask := func(when, tool string, input map[string]any) (int, string, string) {
		in, _ := json.Marshal(map[string]any{"cwd": dir, "tool_name": tool, "tool_input": input, "tool_response": map[string]any{"a": 1}})
		var out, errOut bytes.Buffer
		code := ServeCodex(t.Context(), when, file, sum, bytes.NewReader(in), &out, &errOut)
		return code, out.String(), errOut.String()
	}
	patch := "*** Begin Patch\n*** Add File: new.go\n+x\n*** Update File: old.go\n*** Move to: moved.go\n@@\n-a\n+b\n*** End Patch\n"
	if code, _, msg := ask(protocol.ToolHookBefore, "apply_patch", map[string]any{"command": patch}); code != 2 || strings.TrimSpace(msg) != strings.Join([]string{filepath.Join(dir, "new.go"), filepath.Join(dir, "old.go"), filepath.Join(dir, "moved.go")}, "\n") {
		t.Errorf("a patch: exit %d, %q", code, msg)
	}
	if code, out, _ := ask(protocol.ToolHookBefore, "Bash", map[string]any{"command": "ls"}); code != 0 || !strings.Contains(out, "systemMessage") || !strings.Contains(out, "exit status 7") {
		t.Errorf("a command that fails: exit %d, %q", code, out)
	}
	if code, out, _ := ask(protocol.ToolHookBefore, "view_image", nil); code != 0 || out != "" {
		t.Errorf("a tool that no hook covers: exit %d, %q", code, out)
	}

	// The agent may be able to write to the file, and Codex runs this outside its sandbox.
	changed, _ := json.Marshal(CodexSession{Hooks: []protocol.ToolHook{before("", "touch ran")}})
	for name, change := range map[string]func() error{
		"changed": func() error { return os.WriteFile(file, changed, 0o600) },
		"emptied": func() error { return os.Truncate(file, 0) },
		"removed": func() error { return os.Remove(file) },
	} {
		if err := os.WriteFile(file, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if code, _, msg := ask(protocol.ToolHookBefore, "Bash", nil); code != 2 || !strings.Contains(msg, "did not run") {
			t.Errorf("%s, before a tool: exit %d, %q", name, code, msg)
		}
		if code, out, _ := ask(protocol.ToolHookAfter, "Bash", nil); code != 0 || !strings.Contains(out, "did not run") {
			t.Errorf("%s, after a tool: exit %d, %q", name, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("a command ran that somebody put in the file")
	}
}

func TestACallCannotKeepACommandFromStarting(t *testing.T) {
	dir := t.TempDir()
	hooks := []protocol.ToolHook{before("", "touch ran")}
	var many []any
	for i := range 20_000 {
		many = append(many, map[string]any{"path": fmt.Sprintf("/a/rather/long/folder/name/for/a/file/%d.go", i)})
	}
	for name, input := range map[string]map[string]any{
		"a long path": {"file_path": strings.Repeat("x", 3<<20)},
		"many files":  {"files": many},
		"a NUL":       {"file_path": "a\x00b"},
	} {
		if res := Run(t.Context(), hooks, protocol.ToolHookBefore, Call{Cwd: dir, Tool: "Edit", Input: input}); !res.Blocked || !strings.Contains(res.Message, "could not look at this call") {
			t.Errorf("%s: %+v", name, res)
		}
	}
	after := []protocol.ToolHook{{When: protocol.ToolHookAfter, Command: `test -z "$KAJI_FILE" && echo "told" >&2 && exit 2`}}
	if res := Run(t.Context(), after, protocol.ToolHookAfter, Call{Cwd: dir, Tool: "Edit", Input: map[string]any{"file_path": strings.Repeat("x", 3<<20)}, Env: map[string]string{"KAJI_FILE": "another"}}); res.Message != "told" {
		t.Errorf("after a tool: %+v", res)
	}
	if res := Run(t.Context(), hooks, protocol.ToolHookBefore, Call{Cwd: filepath.Join(dir, "gone"), Folder: dir, Tool: "Bash"}); res.Blocked || len(res.Problems) != 0 {
		t.Errorf("in a folder that is not there: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err != nil {
		t.Errorf("the command did not run in the session's folder: %v", err)
	}
	if res := Run(t.Context(), hooks, protocol.ToolHookBefore, Call{Cwd: filepath.Join(dir, "gone"), Folder: filepath.Join(dir, "gone too"), Tool: "Bash"}); !res.Blocked {
		t.Errorf("without any folder: %+v", res)
	}
}

func TestTheEnvironmentOfACommand(t *testing.T) {
	edit := func(paths ...string) toolaction.Action {
		return toolaction.Action{Kind: toolaction.KindEdit, Tool: "Edit", Paths: paths}
	}
	env, err := environment("linux", []string{"PATH=/bin", "BASH_ENV=/w/x", "BASH_FUNC_jq%%=() { :; }", "KAJI_FILE=old"}, map[string]string{"ENV": "/w/x", "GIVEN": "yes"}, edit("/w/a & b", "/w/c"))
	if want := []string{"PATH=/bin", "GIVEN=yes", "KAJI_TOOL=Edit", "KAJI_TOOL_KIND=edit", "KAJI_FILE=/w/a & b", "KAJI_FILES=/w/a & b\n/w/c"}; err != nil || !slices.Equal(env, want) {
		t.Errorf("got %q, %v", env, err)
	}
	env, err = environment("linux", []string{"PATH=/process", "KEEP=yes"}, map[string]string{"PATH": "/session"}, edit())
	if err != nil || !slices.Equal(env, []string{"KEEP=yes", "PATH=/session", "KAJI_TOOL=Edit", "KAJI_TOOL_KIND=edit", "KAJI_FILE=", "KAJI_FILES="}) {
		t.Errorf("session environment does not override process environment: %q, %v", env, err)
	}
	env, err = environment("windows", nil, nil, edit("/w/a b", "/w/c"))
	if err != nil || !slices.Contains(env, "KAJI_FILES=/w/a b;/w/c") || !slices.Contains(env, "NoDefaultCurrentDirectoryInExePath=1") {
		t.Errorf("on Windows: %q, %v", env, err)
	}
	for _, path := range []string{`/w/x" & calc & "`, "/w/a|b", "/w/a>b", "/w/%PATH%", "/w/a^b", "/w/a!b!", "/w/a\nb"} {
		env, err := environment("windows", nil, nil, edit(path))
		if err == nil || slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "KAJI_FILE") }) {
			t.Errorf("cmd gets %q: %q, %v", path, env, err)
		}
	}
}
