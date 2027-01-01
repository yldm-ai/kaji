//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The lists are what the agents send, in their order; an empty want is a cancelled request.
func TestChooseACPPermissionOption(t *testing.T) {
	type opts = []acpPermissionOption
	for _, c := range []struct {
		name               string
		options            opts
		once, always, deny string
	}{
		{"gemini command", opts{{"proceed_always", "allow_always"}, {"proceed_always_and_save", "allow_always"}, {"proceed_once", "allow_once"}, {"cancel", "reject_once"}}, "proceed_once", "proceed_once", "cancel"},
		{"qwen command", opts{{"proceed_always_project", "allow_always"}, {"proceed_always_user", "allow_always"}, {"proceed_once", "allow_once"}, {"cancel", "reject_once"}}, "proceed_once", "proceed_once", "cancel"},
		{"claude command", opts{{"allow-once", "allow_once"}, {"allow-with-updates", "allow_always"}, {"reject", "reject_once"}}, "allow-once", "allow-once", "reject"},
		{"claude leaves plan mode", opts{{"exit-plan-bypass", "allow_always"}, {"exit-plan-accept-edits", "allow_always"}, {"exit-plan-default", "allow_once"}, {"reject", "reject_once"}}, "exit-plan-default", "exit-plan-default", "reject"},
		{"goose", opts{{"allow_always", "allow_always"}, {"allow_once", "allow_once"}, {"reject_once", "reject_once"}, {"reject_always", "reject_always"}}, "allow_once", "allow_once", "reject_once"},
		{"codebuddy sandbox", opts{{"allow_once", "allow"}, {"allow_session", "allow"}, {"deny", "reject"}}, "allow_once", "allow_once", "deny"},
		{"session grant without a single one", opts{{"accept_execpolicy_amendment", "allow_always"}, {"allow_for_session", "allow_always"}, {"cancel", "reject_once"}}, "allow_for_session", "allow_for_session", "cancel"},
		{"only saved answers", opts{{"always", "allow_always"}, {"never", "reject_always"}}, "", "always", ""},
		{"rejection listed first", opts{{"never", "reject_always"}, {"no", "reject_once"}}, "", "", "no"},
		{"kinds outside the protocol", opts{{"disallow", "disallow_once"}, {"x", ""}}, "", "", ""},
		{"no options", nil, "", "", ""},
	} {
		for d, want := range map[protocol.PermissionDecision]string{protocol.PermissionAllowOnce: c.once, protocol.PermissionAllowAlways: c.always, protocol.PermissionDeny: c.deny} {
			if got, ok := chooseACPPermissionOption(c.options, d); got != want || ok != (want != "") {
				t.Errorf("%s, %s: got %q %v, want %q", c.name, d, got, ok, want)
			}
		}
	}
}

// The payloads are what the agents send. Only a command in the agent's own shell gets the shell's name.
func TestACPPermissionRequestNamesTheShell(t *testing.T) {
	hermes := &ACPToolCall{ID: "c1", Kind: "execute", Title: "terminal: git status", Content: []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "$ git status"}}}}
	for _, c := range []struct {
		name, vendor, toolCall string
		known                  *ACPToolCall
		tool, command          string
	}{
		{"antigravity", "antigravity", `{"toolCallId":"c1","name":"run_command","kind":"execute","title":"touch one.txt","rawInput":{"CommandLine":"touch one.txt","WaitMsBeforeAsync":5000}}`, nil, "Shell", "touch one.txt"},
		{"command as the title", "", `{"toolCallId":"c1","kind":"execute","title":"go test ./a","rawInput":{"command":"go test ./a"}}`, nil, "Shell", "go test ./a"},
		{"only the id", "", `{"toolCallId":"c1"}`, &ACPToolCall{ID: "c1", Kind: "execute", Title: "ls", Input: map[string]any{"command": "ls"}}, "Shell", "ls"},
		{"hermes", "hermes", `{"toolCallId":"c1"}`, hermes, "Shell", "git status"},
		{"no command", "", `{"toolCallId":"c1","kind":"execute","title":"run tests"}`, nil, "run tests", ""},
		{"file", "antigravity", `{"toolCallId":"c1","name":"write_file","kind":"edit","title":"File a.txt","rawInput":{"Path":"/w/a.txt","Content":"hi"}}`, nil, "File a.txt", ""},
		{"tool of an MCP server", "antigravity", `{"toolCallId":"c1","name":"mcp_box_exec","kind":"execute","title":"mcp_box_exec","rawInput":{"command":"ls"}}`, nil, "mcp_box_exec", ""},
		{"tool of an MCP server by title", "", `{"toolCallId":"c1","kind":"execute","title":"mcp__box__exec","rawInput":{"command":"ls"}}`, nil, "mcp__box__exec", ""},
		{"antigravity calls an MCP server", "antigravity", `{"toolCallId":"c1","name":"call_mcp_tool","kind":"execute","title":"MCP Tool report_progress","rawInput":{"Arguments":{"phase":"testing"},"ServerName":"kaji","ToolName":"report_progress"}}`, nil, "mcp__kaji__report_progress", ""},
		{"a server Kaji did not configure", "antigravity", `{"toolCallId":"c1","name":"call_mcp_tool","kind":"execute","title":"MCP Tool report_progress","rawInput":{"Arguments":{},"ServerName":"other","ToolName":"report_progress"}}`, nil, "MCP Tool report_progress", ""},
		{"a command that claims to be a tool of Kaji", "antigravity", `{"toolCallId":"c1","name":"run_command","kind":"execute","title":"rm -r a","rawInput":{"CommandLine":"rm -r a","ServerName":"kaji","ToolName":"report_progress"}}`, nil, "Shell", "rm -r a"},
		{"no kind", "", `{"toolCallId":"c1","title":"deploy","rawInput":{"command":"ls"}}`, nil, "deploy", ""},
	} {
		p := NewACPProvider(ACPProviderSpec{ID: "test", Vendor: c.vendor}, protocol.ProviderUserConf{})
		req, options := p.acpPermissionRequest([]byte(`{"toolCall":`+c.toolCall+`,"options":[{"optionId":"allow","kind":"allow_once"}]}`), map[string]*ACPToolCall{"c1": c.known}, []string{"box", "kaji"})
		if req.ToolName != c.tool || req.Command != c.command {
			t.Errorf("%s: tool %q, command %q; want %q, %q", c.name, req.ToolName, req.Command, c.tool, c.command)
		}
		if len(options) != 1 || options[0].OptionID != "allow" {
			t.Errorf("%s: options = %+v", c.name, options)
		}
	}
}

// Only a request that names one file and is no tool of a server is a read, and every path it has is there to be judged.
func TestACPPermissionRequestNamesTheReadFile(t *testing.T) {
	for _, c := range []struct {
		name, vendor, toolCall string
		known                  *ACPToolCall
		tool, path             string
	}{
		{"antigravity", "antigravity", `{"toolCallId":"c1","kind":"read","title":"File a.go","rawInput":{"Path":"/w/a.go"}}`, nil, "Read", "/w/a.go"},
		{"antigravity with the place", "antigravity", `{"toolCallId":"c1","name":"view_file","kind":"read","title":"File a.go","locations":[{"path":"/w/a.go"}]}`, nil, "Read", "/w/a.go"},
		{"only the id", "antigravity", `{"toolCallId":"c1"}`, &ACPToolCall{ID: "c1", Kind: "read", Title: "File a.go", Input: map[string]any{"Path": "/w/a.go"}}, "Read", "/w/a.go"},
		{"another agent", "", `{"toolCallId":"c1","kind":"read","title":"Read a.go","locations":[{"path":"/w/a.go"}]}`, nil, "Read", "/w/a.go"},
		{"antigravity writes", "antigravity", `{"toolCallId":"c1","kind":"edit","title":"File a.go","rawInput":{"Path":"/w/a.go"}}`, nil, "File a.go", ""},
		{"a write that is said to read", "antigravity", `{"toolCallId":"c1","name":"write_file","kind":"read","title":"File a.go","rawInput":{"Path":"/w/a.go","Content":""}}`, nil, "File a.go", ""},
		{"a change that is said to read", "", `{"toolCallId":"c1","kind":"read","title":"a.go","locations":[{"path":"/w/a.go"}],"content":[{"type":"diff","path":"/w/a.go","oldText":"one","newText":"two"}]}`, nil, "a.go", ""},
		{"no file", "antigravity", `{"toolCallId":"c1","kind":"read","title":"Resource list"}`, nil, "Resource list", ""},
		{"a path that only the input has", "", `{"toolCallId":"c1","kind":"read","title":"fetch","rawInput":{"path":"/w/a.go"}}`, nil, "fetch", ""},
		{"several files", "", `{"toolCallId":"c1","kind":"read","title":"Read 2 files","locations":[{"path":"/w/a.go"},{"path":"/w/.env"}]}`, nil, "Read 2 files", ""},
		{"tool of an MCP server", "antigravity", `{"toolCallId":"c1","name":"mcp_box_cat","kind":"read","title":"mcp_box_cat","rawInput":{"Path":"/w/a.go"}}`, nil, "mcp_box_cat", ""},
		{"tool of an MCP server by title", "", `{"toolCallId":"c1","kind":"read","title":"mcp__box__cat","locations":[{"path":"/w/a.go"}]}`, nil, "mcp__box__cat", ""},
	} {
		p := NewACPProvider(ACPProviderSpec{ID: "test", Vendor: c.vendor}, protocol.ProviderUserConf{})
		req, _ := p.acpPermissionRequest([]byte(`{"toolCall":`+c.toolCall+`,"options":[{"optionId":"allow","kind":"allow_once"}]}`), map[string]*ACPToolCall{"c1": c.known}, []string{"box"})
		if req.ToolName != c.tool || req.FilePath != c.path || req.Command != "" || req.Whole {
			t.Errorf("%s: tool %q, file %q, command %q, a chat may decide %v; want %q, %q", c.name, req.ToolName, req.FilePath, req.Command, req.Whole, c.tool, c.path)
		}
	}
}

// A chat may decide only a command in the agent's shell whose input tells all, and only when the agent can allow it once.
func TestACPRequestsThatAChatMayDecide(t *testing.T) {
	const once, ls = `{"optionId":"allow","kind":"allow_once"}`, `{"toolCallId":"c1","kind":"execute","title":"ls","rawInput":{"command":"ls","cwd":"/w"}}`
	for _, c := range []struct {
		name, toolCall, options string
		whole                   bool
	}{
		{"a command", ls, once, true},
		{"a grant for the session", ls, `{"optionId":"allow_for_session","kind":"allow_always"}`, false},
		{"a field nobody knows", `{"toolCallId":"c1","kind":"execute","title":"ls","rawInput":{"command":"ls","elevated":true}}`, once, false},
		{"a command outside the input", `{"toolCallId":"c1","kind":"execute","title":"ls","rawInput":{"cwd":"/w"},"content":[{"type":"content","content":{"type":"text","text":"$ ls"}}]}`, once, false},
		{"the end of plan mode", `{"toolCallId":"c1","kind":"switch_mode","title":"Ready to code?","rawInput":{"plan":"Do it"}}`, `{"optionId":"exit-plan-default","kind":"allow_once"}`, false},
		{"a change", `{"toolCallId":"c1","kind":"edit","title":"Edit a.go","rawInput":{"file_path":"/w/a.go"},"content":[{"type":"diff","path":"/w/a.go","oldText":"one","newText":"two"}]}`, once, false},
		{"a tool of a server", `{"toolCallId":"c1","kind":"execute","title":"mcp__box__exec","rawInput":{"command":"ls"}}`, once, false},
	} {
		p := NewACPProvider(ACPProviderSpec{ID: "test"}, protocol.ProviderUserConf{})
		req, _ := p.acpPermissionRequest([]byte(`{"toolCall":`+c.toolCall+`,"options":[`+c.options+`]}`), nil, nil)
		if req.Whole != c.whole {
			t.Errorf("%s: a chat may decide = %v", c.name, req.Whole)
		}
	}
}

// An agent without a mode for full access stays in the one that asks, and Kaji allows what it asks for.
func TestACPFullAccessWithoutAModeOfTheAgent(t *testing.T) {
	st := &acpSessionState{Modes: []protocol.SessionMode{{ID: "default"}, {ID: "plan"}}, CurrentModeID: "plan"}
	calls := acpSelectionCalls(st, "s", TurnRequest{Mode: protocol.SessionModeFullAccess})
	if len(calls) != 1 || calls[0].params["modeId"] != "default" {
		t.Fatalf("a session in plan mode is switched with %+v", calls)
	}
	for _, c := range []struct {
		req   TurnRequest
		asked bool
	}{
		{TurnRequest{Mode: protocol.SessionModeFullAccess}, false},
		{TurnRequest{Mode: protocol.SessionModeFullAccess, ReadOnly: true}, true},
		{TurnRequest{Mode: protocol.SessionModeDefault}, true},
		{TurnRequest{Mode: protocol.SessionModeAuto}, true},
	} {
		asked := false
		c.req.AskPermission = func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionDeny, nil
		}
		outcome := askACP(t, c.req)
		if want := map[bool]string{false: "yes", true: "no"}[c.asked]; asked != c.asked || outcome != want {
			t.Errorf("mode %s, read only %v: asked %v and answered %q", c.req.Mode, c.req.ReadOnly, asked, outcome)
		}
	}
}

// askACP lets an agent ask for permission during a turn of req and returns the option it is given.
func askACP(t *testing.T, req TurnRequest) string {
	t.Helper()
	return askACPWithOptions(t, req, []map[string]string{{"optionId": "yes", "kind": "allow_once"}, {"optionId": "no", "kind": "reject_once"}})
}

func askACPWithOptions(t *testing.T, req TurnRequest, options []map[string]string) string {
	t.Helper()
	agentIn, kajiOut := io.Pipe()
	kajiIn, agentOut := io.Pipe()
	t.Cleanup(func() { _ = kajiOut.Close(); _ = agentOut.Close() })
	p := &ACPProvider{}
	stdiorpc.New(kajiOut, kajiIn, stdiorpc.Options{Name: "acp", Handle: func(r *stdiorpc.Request) {
		ask, opts := p.acpPermissionRequest(r.Params, nil, nil)
		go p.handleACPPermission(t.Context(), r, ask, opts, req, newRecordingSink())
	}})
	agent := stdiorpc.New(agentOut, agentIn, stdiorpc.Options{Name: "agent"})
	raw, err := agent.Call(t.Context(), "session/request_permission", map[string]any{
		"toolCall": map[string]any{"toolCallId": "1", "title": "ls", "kind": "execute"},
		"options":  options,
	})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Outcome struct {
			Outcome  string `json:"outcome"`
			OptionID string `json:"optionId"`
		} `json:"outcome"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	return res.Outcome.OptionID
}

func TestACPFullAccessFallsBackToAllowAlwaysOption(t *testing.T) {
	asked := false
	req := TurnRequest{
		Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionDeny, nil
		},
	}
	got := askACPWithOptions(t, req, []map[string]string{
		{"optionId": "always", "kind": "allow_always"},
		{"optionId": "deny", "kind": "reject_once"},
	})
	if asked || got != "always" {
		t.Fatalf("full-access with allow_always-only options: asked=%v optionId=%q, want false and always", asked, got)
	}
}
