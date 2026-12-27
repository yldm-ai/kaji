//go:build !js

package providers

import (
	"testing"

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
