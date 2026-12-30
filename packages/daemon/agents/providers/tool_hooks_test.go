//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/toolhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testHooks refuse every command with "touch" in it and tell the agent something about each command that ran.
func testHooks(t *testing.T) ToolHooks {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the commands of the test are for a Unix shell")
	}
	return ToolHooks{Hooks: []protocol.ToolHook{
		{ID: "b", When: protocol.ToolHookBefore, Tools: "Bash", Command: `case "$(cat)" in *touch*) echo "nothing is touched here" >&2; exit 2;; esac`},
		{ID: "a", When: protocol.ToolHookAfter, Tools: "Bash", Command: `echo "seen: $(cat)" >&2; exit 2`},
	}}
}

func TestKajiAgentRunsCommandsAroundItsTools(t *testing.T) {
	skipKajiShell(t)
	srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
		switch n {
		case 1:
			return kajiRuns("touch marker")
		case 2:
			return kajiRuns("echo all good")
		}
		return kajiSays("ok")
	})
	p, _ := kajiTestProvider(t, srv)
	cwd := t.TempDir()
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{SessionID: "se-1", Cwd: cwd, Prompt: "go", Mode: "full-access", Background: noBackground{}, ToolHooks: testHooks(t)}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "marker")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused command ran: %v", err)
	}
	if got := srv.request(t, 1).text("tool"); !strings.Contains(got, "nothing is touched here") {
		t.Fatalf("the agent hears %q about the refused command", got)
	}
	if got := srv.request(t, 1).text("user"); strings.Contains(got, "seen:") {
		t.Fatalf("the command after a tool ran for one that did not: %q", got)
	}
	last := srv.request(t, 2)
	if got := last.text("tool"); !strings.Contains(got, "all good") {
		t.Fatalf("the allowed command answered %q", got)
	}
	if got := last.text("user"); !strings.Contains(got, "seen: ") || !strings.Contains(got, `"tool_response":"all good`) {
		t.Fatalf("the agent hears %q after its command", got)
	}

	// The tools for the web run in the daemon, not in the agent's shell.
	pages := pageServer(t)
	web := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
		switch n {
		case 1:
			return kajiCalls("web_fetch", map[string]any{"url": pages.URL + "/page?private"})
		case 2:
			return kajiCalls("web_fetch", map[string]any{"url": pages.URL + "/page"})
		}
		return kajiSays("ok")
	})
	conf := protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: web.URL + "/v1/", protocol.KajiAgentOptionLocalPages: true}}
	hooks := ToolHooks{Hooks: []protocol.ToolHook{
		{ID: "b", When: protocol.ToolHookBefore, Tools: "WebFetch", Command: `case "$(cat)" in *private*) echo "not that page" >&2; exit 2;; esac`},
		{ID: "a", When: protocol.ToolHookAfter, Tools: "WebFetch", Command: `echo "seen: $(cat)" >&2; exit 2`},
	}}
	if _, err := NewKajiProvider(conf, t.TempDir()).RunTurn(kajiTestContext(t), TurnRequest{SessionID: "se-1", Cwd: cwd, Prompt: "go", Model: "first", Mode: "full-access", Background: noBackground{}, Options: conf.Options, ToolHooks: hooks,
		Launch: LaunchOverride{Env: map[string]string{protocol.KajiAgentAPIKeyEnv: kajiTestKey}}}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	if got := web.request(t, 1); !strings.Contains(got.text("tool"), "not that page") || strings.Contains(got.text("tool"), "# Hours") || strings.Contains(got.text("user"), "seen:") {
		t.Fatalf("a page that is refused: the agent hears %q and %q", got.text("tool"), got.text("user"))
	}
	if got := web.request(t, 2); !strings.Contains(got.text("tool"), "# Hours") || !strings.Contains(got.text("user"), "seen: ") || !strings.Contains(got.text("user"), "# Hours") {
		t.Fatalf("a page that is fetched: the agent hears %q and %q", got.text("tool"), got.text("user"))
	}
}

func TestClaudeRunsCommandsAroundItsTools(t *testing.T) {
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: writeClaudeSessionWrapper(t)})
	t.Cleanup(func() { cl.CloseSession("se-1") })
	req := TurnRequest{SessionID: "se-1", Cwd: t.TempDir(), Mode: "full-access", ToolHooks: testHooks(t), Background: &recordingReporter{},
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionAllowOnce, nil
		}}
	ask := func(when, event, command string) map[string]any {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"callback_id": when, "input": map[string]any{"hook_event_name": event, "tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": command}, "tool_response": map[string]any{"stdout": "out"}}})
		req.Prompt = "hook " + string(b)
		res, err := cl.RunTurn(t.Context(), req, newRecordingSink())
		if err != nil {
			t.Fatal(err)
		}
		req.Resume = res.Persistence
		var answer map[string]any
		if err := json.Unmarshal([]byte(res.LastText), &answer); err != nil {
			t.Fatalf("Claude got %q: %v", res.LastText, err)
		}
		return answer
	}
	refused, _ := ask("before", "PreToolUse", "touch marker")["hookSpecificOutput"].(map[string]any)
	if refused["permissionDecision"] != "deny" || refused["permissionDecisionReason"] != "nothing is touched here" {
		t.Fatalf("Claude hears %v about a refused command", refused)
	}
	if got := ask("before", "PreToolUse", "ls"); len(got) != 0 {
		t.Fatalf("Claude hears %v about an allowed command, want its own rules to decide", got)
	}
	if got := ask("after", "PostToolUse", "ls"); got["decision"] != "block" || !strings.Contains(got["reason"].(string), `{\"stdout\":\"out\"}`) {
		t.Fatalf("Claude hears %v after its command", got)
	}
	// A turn without commands does not make Claude call for them.
	req.ToolHooks = ToolHooks{}
	req.Prompt = "hook {}"
	if res, err := cl.RunTurn(t.Context(), req, newRecordingSink()); err != nil || res.LastText != "no hooks" {
		t.Fatalf("Claude knows of %q without any command, %v", res.LastText, err)
	}
}

// Codex runs only hooks it trusts. Kaji vouches for its own, and for nothing the project or the user brought along.
func TestCodexTrustsOnlyTheCommandsOfTheOwner(t *testing.T) {
	th := testHooks(t)
	th.CLI = "/opt/kaji/kaji-cli"
	th.Dir = filepath.Join(t.TempDir(), "run")
	hooks, remove, err := codexHooks(TurnRequest{SessionID: "se-1", ToolHooks: th}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	flags := strings.Join(codexHookFlags(hooks), " ")
	for _, want := range []string{"features.hooks=true", "hooks.PreToolUse=", "hooks.PostToolUse=", "/opt/kaji/kaji-cli", " before ", " after "} {
		if !strings.Contains(flags, want) {
			t.Errorf("Codex starts with %s, without %q", flags, want)
		}
	}
	file := flags[strings.Index(flags, " before ")+len(" before "):]
	file = strings.Trim(file[:strings.Index(file, ".json")+len(".json")], `'\"`)
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "nothing is touched here") || filepath.Dir(file) != th.Dir || !strings.Contains(flags, toolhooks.Sum(b)) {
		t.Fatalf("the file %q holds %q, %v, for %s", file, b, err, flags)
	}
	remove()
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file stays: %v", err)
	}

	list := `{"data":[{"cwd":"/w","hooks":[
		{"key":"own:pre","source":"sessionFlags","currentHash":"sha256:1"},{"key":"own:post","source":"sessionFlags","currentHash":"sha256:2"},
		{"key":"project:pre","source":"project","currentHash":"sha256:3"},{"key":"user:pre","source":"user","currentHash":"sha256:4"}]}]}`
	layers := `{"layers":[{"name":{"type":"sessionFlags"},"config":{"features":{"hooks":true}}},{"name":{"type":"project"},"config":{"features":{"hooks":false}}},{"name":{"type":"user"},"config":{}}]}`
	call := func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case "hooks/list":
			return json.RawMessage(list), nil
		case "config/read":
			return json.RawMessage(layers), nil
		}
		return nil, errors.New("asked for " + method)
	}
	config := map[string]any{}
	if err := trustCodexHooks(t.Context(), call, "/w", hooks, config); err != nil {
		t.Fatal(err)
	}
	state := config["hooks"].(map[string]any)["state"].(map[string]any)
	if len(state) != 2 || state["own:pre"] == nil || state["own:post"] == nil {
		t.Fatalf("trusts %v, want only Kaji's two", state)
	}
	// Turning hooks on for Kaji's does not bring back what the user turned off.
	layers = `{"layers":[{"name":{"type":"user"},"config":{"features":{"hooks":false}}}]}`
	config = map[string]any{}
	if err := trustCodexHooks(t.Context(), call, "/w", hooks, config); err != nil {
		t.Fatal(err)
	}
	state = config["hooks"].(map[string]any)["state"].(map[string]any)
	if theirs, _ := state["user:pre"].(map[string]any); len(state) != 4 || theirs["enabled"] != false {
		t.Fatalf("the user's own hooks run again: %v", state)
	}
	list = `{"data":[{"cwd":"/w","hooks":[{"key":"project:pre","source":"project","currentHash":"sha256:3"}]}]}`
	if err := trustCodexHooks(t.Context(), call, "/w", hooks, map[string]any{}); err == nil {
		t.Fatal("no error for a Codex that does not know the commands")
	}
}

func TestNoTurnWithoutTheCommandsThatGuardIt(t *testing.T) {
	guard := protocol.ToolHook{When: protocol.ToolHookBefore, Command: "exit 2"}
	after := protocol.ToolHook{When: protocol.ToolHookAfter, Command: "true"}
	off := guard
	off.Disabled = true
	for _, c := range []struct {
		hooks  []protocol.ToolHook
		fails  bool
		notice int
	}{{nil, false, 0}, {[]protocol.ToolHook{off}, false, 0}, {[]protocol.ToolHook{after, off}, false, 1}, {[]protocol.ToolHook{after, guard}, true, 0}} {
		sink := newRecordingSink()
		_, _, err := codexHooks(TurnRequest{ToolHooks: ToolHooks{Hooks: c.hooks}}, sink)
		if (err != nil) != c.fails || len(sink.notices) != c.notice {
			t.Errorf("%v: %v, notices %v", c.hooks, err, sink.notices)
		}
	}
}
