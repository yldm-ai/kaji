//go:build !js

package providers

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// grokACPArgs start Grok Build as an ACP agent. The mode comes before the subcommand and is always given: a user's own `permission_mode = "always-approve"` in ~/.grok/config.toml would otherwise keep Grok from asking, whatever mode the session is in.
// Note: see .agents/notes/implemented/feature/2027-01-02-grok-build-is-a-built-in-agent.md.
var grokACPArgs = []string{"--permission-mode", "default", "agent", "stdio"}

func grokSpec() ACPProviderSpec {
	return ACPProviderSpec{
		ID:             "grok",
		Label:          "Grok",
		Description:    "xAI Grok Build coding agent",
		Command:        "grok",
		Args:           slices.Clone(grokACPArgs),
		DocsURL:        "https://docs.x.ai/build/overview",
		InstallCommand: "curl -fsSL https://x.ai/cli/install.sh | bash",
		Models: []protocol.AgentModelDefinition{
			{Provider: "grok", ID: "grok-4.6", Label: "Grok 4.6", IsDefault: true, IsSelectable: true},
			{Provider: "grok", ID: "grok-4.5", Label: "Grok 4.5", IsSelectable: true},
		},
		Vendor: "grok",
	}
}

// withoutGrokPreset leaves out what the ACP preset for Grok saved before Grok was built in. Its command would count as one of the user's own and take away the sign-in check and the mode that asks.
func withoutGrokPreset(conf protocol.ProviderUserConf) protocol.ProviderUserConf {
	preset, ok := FindACPCatalogEntry("grok")
	if !ok || conf.Extends != "acp" || !slices.Equal(conf.Command, preset.Command) {
		return conf
	}
	conf.Extends, conf.Command = "", nil
	if conf.Label == preset.Title {
		conf.Label = ""
	}
	if conf.Description == preset.Description {
		conf.Description = ""
	}
	return conf
}

// grokSignedOut asks `grok models`, which says in its first line whether the account of its GROK_HOME is signed in and ends with 0 either way. With an API key Grok needs no account.
func (p *ACPProvider) grokSignedOut(ctx context.Context, launch LaunchOverride) bool {
	// A command of the user's own ends in the arguments for ACP, so there is none to ask with.
	if len(launch.Command) > 0 {
		return false
	}
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	env := launch.environ(map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"})
	if !ok || slices.ContainsFunc(env, func(kv string) bool {
		name, value, _ := strings.Cut(kv, "=")
		return name == "XAI_API_KEY" && strings.TrimSpace(value) != ""
	}) {
		return false
	}
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.Dir = probeDir()
	cmd.Env = env
	addBinaryDirs(cmd)
	cmd.WaitDelay = 100 * time.Millisecond
	out, _ := cmd.CombinedOutput()
	return strings.Contains(string(out), "You are not authenticated")
}

// latestGrokRelease reads the version that Grok's own updater installs by default.
func latestGrokRelease(ctx context.Context, _ string, _ LaunchOverride) (string, error) {
	b, err := fetchRelease(ctx, "https://x.ai/cli/stable")
	return strings.TrimSpace(string(b)), err
}

// grokMCPRequest reads a call to a tool of an MCP server, which Grok makes through its own use_tool. Grok titles such a call with the full name of the tool and fills in the variant, while the model writes only what the tool takes, so all three have to agree.
func grokMCPRequest(call ACPToolCall) (server, tool string, args map[string]any) {
	if in := inputMap(call.Input); call.Kind != "other" || call.Title != firstString(in, "tool_name") || firstString(in, "variant") != "UseTool" {
		return "", "", nil
	}
	return grokMCPTool(call)
}

// grokMCPTool splits the full name of the tool that a use_tool call names into the server and the tool, for a server that the turn configured.
func grokMCPTool(call ACPToolCall) (server, tool string, args map[string]any) {
	in := inputMap(call.Input)
	full := firstString(in, "tool_name")
	// A name may itself hold the separator, so the longest configured server counts.
	for _, name := range call.MCPServers {
		if rest, ok := strings.CutPrefix(full, name+"__"); ok && rest != "" && len(name) > len(server) {
			server, tool = name, rest
		}
	}
	if tool == "" {
		return "", "", nil
	}
	return server, tool, inputMap(in["tool_input"])
}

// GrokToolCall names a call to a tool of an MCP server "server.tool" and adds the exit code of a command. Everything else follows the protocol.
func GrokToolCall(call ACPToolCall, _ *ACPToolCall) (string, *protocol.ToolCallDetail) {
	out := inputMap(call.Output)
	server, tool, args := grokMCPRequest(call)
	if call.Title == "use_tool" {
		// The first message about the call, which names its row.
		server, tool, args = grokMCPTool(call)
	}
	if tool != "" {
		detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: args}
		if result := inputMap(out["output"]); result != nil {
			detail.Output = firstString(result, "OkayOutput")
		}
		if detail.Output == "" && call.Output != nil {
			detail.Output = stringOf(call.Output)
		}
		return server + "." + tool, detail
	}
	if call.Kind != "execute" {
		return "", nil
	}
	detail := acpToolDetail(call)
	if detail.Output == "" {
		detail.Output = firstString(out, "output_for_prompt")
	}
	if code, ok := out["exit_code"].(float64); ok {
		c := int(code)
		detail.ExitCode = &c
	}
	return "", detail
}
