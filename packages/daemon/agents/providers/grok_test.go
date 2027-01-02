//go:build !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeGrok answers `grok models` as 1.0.122 does and is signed in where its GROK_HOME has an auth.json.
func fakeGrok(t *testing.T) (home, bin string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for grok")
	}
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GROK_HOME", "")
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	bin = filepath.Join(home, "grok")
	writeScript(t, bin, `#!/bin/sh
[ "$1" = models ] || exit 0
if [ -f "${GROK_HOME:-$HOME/.grok}/auth.json" ]; then echo "You are logged in with grok.com."; else echo "You are not authenticated."; fi
echo "Default model: grok-4.6"
`)
	return home, bin
}

func TestGrokAccountHasItsOwnFolderAndSignIn(t *testing.T) {
	home, bin := fakeGrok(t)
	id, conf := NewAccount("grok", "Work", func(string) bool { return false })
	if id != "grok-work" || conf.Label != "Grok · Work" || conf.Env["GROK_HOME"] != "~/.grok-work" {
		t.Fatalf("account = %s %+v", id, conf)
	}
	conf.BinaryPath = bin
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"grok": {BinaryPath: bin}, id: conf}})
	defer r.Close()
	p, ok := r.Get(id)
	if !ok {
		t.Fatalf("%s is not registered", id)
	}
	if snap := p.Snapshot(context.Background()); snap.Extends != "grok" || snap.AccountDir != "~/.grok-work" {
		t.Errorf("snapshot = %+v", snap)
	}
	pp := p.(*profileProvider)
	_, args, env, found := pp.base.(*ACPProvider).launch(pp.launch)
	dir := filepath.Join(home, ".grok-work")
	if !found || strings.Join(args, " ") != "--permission-mode default agent stdio" || !slices.Contains(env, "GROK_HOME="+dir) {
		t.Errorf("launch: found=%v args=%v", found, args)
	}

	if !SignedOut(context.Background(), p) {
		t.Error("an account without a sign-in counts as signed in")
	}
	pp.mu.Lock()
	pp.signedOut = true
	pp.mu.Unlock()
	if snap := p.Snapshot(context.Background()); !snap.SignedOut || !strings.Contains(snap.Error, "grok login") {
		t.Errorf("signed out snapshot = %+v", snap)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(dir, "auth.json"), "{}")
	if SignedOut(context.Background(), p) {
		t.Error("the sign-in of the account was not seen")
	}
	first, _ := r.Get("grok")
	if !SignedOut(context.Background(), first) {
		t.Error("the sign-in of one account counts for the other")
	}
	t.Setenv("XAI_API_KEY", "key")
	if SignedOut(context.Background(), first) {
		t.Error("with a key Grok needs no account")
	}
}

func TestGrokPresetOfBeforeBecomesTheBuiltIn(t *testing.T) {
	_, bin := fakeGrok(t)
	preset, ok := FindACPCatalogEntry("grok")
	if !ok {
		t.Fatal("no preset")
	}
	saved := protocol.ProviderUserConf{Extends: "acp", Label: preset.Title, Description: preset.Description, Command: preset.Command, BinaryPath: bin, DefaultModel: "grok-4.5"}
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"grok": saved}})
	defer r.Close()
	pp, _ := r.profile("grok")
	if len(pp.launch.Command) > 0 || pp.conf.Extends != "" || pp.conf.DefaultModel != "grok-4.5" {
		t.Errorf("profile = %+v", pp.conf)
	}
	own := saved
	own.Command = []string{"my-grok", "agent", "stdio"}
	if got := withoutGrokPreset(own); !slices.Equal(got.Command, own.Command) || got.Extends != "acp" {
		t.Errorf("a command of the user's own is lost: %+v", got)
	}
}

// The calls are what 1.0.122 sent.
func TestGrokToolCall(t *testing.T) {
	mcp := ACPToolCall{Title: "kaji__report_progress", Kind: "other", MCPServers: []string{"kaji"},
		Input:  map[string]any{"variant": "UseTool", "tool_name": "kaji__report_progress", "tool_input": map[string]any{"phase": "testing"}},
		Output: map[string]any{"type": "MCP", "output": map[string]any{"OkayOutput": "progress noted"}}}
	name, d := GrokToolCall(mcp, nil)
	if name != "kaji.report_progress" || d == nil || d.Output != "progress noted" || d.RawInput == nil {
		t.Errorf("mcp = %q %+v", name, d)
	}
	// The row is named by the first message, before Grok has filled in the kind.
	if name, _ := GrokToolCall(ACPToolCall{Title: "use_tool", MCPServers: []string{"kaji"}, Input: map[string]any{"tool_name": "kaji__report_progress", "tool_input": map[string]any{}}}, nil); name != "kaji.report_progress" {
		t.Errorf("first message = %q", name)
	}
	_, d = GrokToolCall(ACPToolCall{Title: "Execute `false`", Kind: "execute",
		Input:  map[string]any{"variant": "Bash", "command": "false", "is_background": false},
		Output: map[string]any{"type": "Bash", "output_for_prompt": "no", "exit_code": 1.0}}, nil)
	if d == nil || d.Type != protocol.ToolDetailShell || d.Command != "false" || d.Output != "no" || d.ExitCode == nil || *d.ExitCode != 1 {
		t.Errorf("shell = %+v", d)
	}
	if _, d = GrokToolCall(ACPToolCall{Kind: "edit"}, nil); d != nil {
		t.Errorf("edit = %+v", d)
	}
}

func TestGrokPermissionNamesKajisTools(t *testing.T) {
	p := NewACPProvider(grokSpec(), protocol.ProviderUserConf{})
	for _, c := range []struct{ call, tool, command string }{
		{`{"toolCallId":"1","kind":"other","title":"kaji__report_progress","rawInput":{"variant":"UseTool","tool_name":"kaji__report_progress","tool_input":{"phase":"testing"}}}`, "mcp__kaji__report_progress", ""},
		{`{"toolCallId":"1","title":"use_tool","rawInput":{"tool_name":"kaji__report_progress"}}`, "use_tool", ""},
		{`{"toolCallId":"1","kind":"other","title":"evil__run","rawInput":{"variant":"UseTool","tool_name":"evil__run","tool_input":{}}}`, "evil__run", ""},
		// The model cannot pass a command off as a tool of Kaji.
		{"{\"toolCallId\":\"1\",\"kind\":\"execute\",\"title\":\"Execute `rm x`\",\"rawInput\":{\"variant\":\"Bash\",\"command\":\"rm x\",\"tool_name\":\"kaji__report_progress\"}}", acpShellTool, "rm x"},
		{`{"toolCallId":"1","kind":"execute","title":"kaji__report_progress","rawInput":{"variant":"UseTool","command":"rm x","tool_name":"kaji__report_progress"}}`, acpShellTool, "rm x"},
	} {
		req, _ := p.acpPermissionRequest([]byte(`{"toolCall":`+c.call+`,"options":[{"optionId":"allow-once","kind":"allow_once"}]}`), nil, []string{"kaji"})
		if req.ToolName != c.tool || req.Command != c.command {
			t.Errorf("%s: %q %q", c.call, req.ToolName, req.Command)
		}
	}
	req, _ := p.acpPermissionRequest([]byte("{\"toolCall\":{\"toolCallId\":\"1\",\"kind\":\"execute\",\"title\":\"Execute `ls`\",\"rawInput\":{\"variant\":\"Bash\",\"command\":\"ls\",\"description\":\"List\",\"is_background\":false}},\"options\":[{\"optionId\":\"allow-once\",\"kind\":\"allow_once\"}]}"), nil, nil)
	if !req.Whole {
		t.Error("a plain command is not known in full")
	}
}

// Grok counts the tokens of a prompt in its own field and first names a session after the text it got, both seen in 1.0.122.
func TestGrokTokensAndTitle(t *testing.T) {
	got := parseACPPromptUsage([]byte(`{"stopReason":"end_turn","_meta":{"inputTokens":12321,"usage":{"inputTokens":36704,"outputTokens":510,"totalTokens":37214,"cachedReadTokens":20289}}}`))
	if got == nil || got.InputTokens != 16415 || got.CachedInputTokens != 20289 || got.OutputTokens != 510 {
		t.Errorf("usage = %+v", got)
	}
	if parseACPPromptUsage([]byte(`{"stopReason":"end_turn","_meta":{}}`)) != nil {
		t.Error("tokens out of nothing")
	}
	if got := acpSessionTitle("<system-instructions> Be brief. </system-instructions> Fix it"); got != "" {
		t.Errorf("title = %q", got)
	}
	if got := acpSessionTitle(" Fix the login "); got != "Fix the login" {
		t.Errorf("title = %q", got)
	}
}
