//go:build !js

package session

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type mcpRecordingProvider struct {
	recordingProvider
}

func (p *mcpRecordingProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsSessionPersistence: true, SupportsMcpServers: true}
}

func TestLookAroundPermissionClassification(t *testing.T) {
	prov := &mcpRecordingProvider{recordingProvider: recordingProvider{id: "plain"}}
	mgr, _ := newRewindTestManager(t, prov)
	mgr.SetRuntimeTools(RuntimeTools{
		MCPURL: "http://127.0.0.1:6767" + KajiMCPPath,
		Reads: func(tool string) bool {
			switch tool {
			case "bot_read_memory", "bot_list", "bot_group_list", "bot_list_items", "git_status", "list_workspaces":
				return true
			}
			return false
		},
	})

	dir := t.TempDir()
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd: dir,
		Config: protocol.SessionConfig{
			Provider:        "plain",
			Mode:            protocol.SessionModePlan,
			InjectKajiTools: true,
			Labels: map[string]string{
				"kaji.bot_id":   "bot-1",
				"kaji.bot_role": "look_around",
			},
		},
		Prompt: "scan",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	turn := prov.lastTurn()
	if turn.AskQuestion != nil {
		t.Fatal("look_around must not expose AskQuestion")
	}

	check := func(name string, req protocol.SessionPermissionRequest, want protocol.PermissionDecision) {
		t.Helper()
		resp, err := turn.AskPermissionResponse(t.Context(), req)
		if err != nil {
			t.Fatalf("%s: AskPermissionResponse error: %v", name, err)
		}
		if resp.Decision != want {
			t.Errorf("%s: AskPermissionResponse = %+v, want %s", name, resp, want)
		}
		if want == protocol.PermissionDeny && !strings.Contains(resp.Message, "bot_suggest") {
			t.Errorf("%s: deny message = %q, want guidance mentioning bot_suggest", name, resp.Message)
		}
		if want == protocol.PermissionAllowOnce && resp.Message != "" {
			t.Errorf("%s: allow response should have empty message, got %q", name, resp.Message)
		}
		dec, err := turn.AskPermission(t.Context(), req)
		if err != nil {
			t.Fatalf("%s: AskPermission error: %v", name, err)
		}
		if dec != want {
			t.Errorf("%s: AskPermission = %s, want %s", name, dec, want)
		}
	}

	// Kaji's own bot_suggest and read-only tools are allowed.
	check("kaji bot_suggest", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_suggest"}, protocol.PermissionAllowOnce)
	check("kaji bot_read_memory", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_read_memory"}, protocol.PermissionAllowOnce)
	check("kaji git_status", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__git_status"}, protocol.PermissionAllowOnce)
	check("kaji list_workspaces", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__list_workspaces"}, protocol.PermissionAllowOnce)

	// Non-credential reads and strictly read-only shell commands are allowed.
	check("read go.mod", protocol.SessionPermissionRequest{ToolName: "Read", FilePath: filepath.Join(dir, "go.mod")}, protocol.PermissionAllowOnce)
	check("bash git status", protocol.SessionPermissionRequest{ToolName: "Bash", Command: "git status --short"}, protocol.PermissionAllowOnce)

	// Mutating Kaji MCP tools, browser tools, external MCP tools, edits, network, credential reads, and mutating shell commands remain denied.
	for _, tc := range []struct {
		name string
		req  protocol.SessionPermissionRequest
	}{
		{"kaji create_session", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__create_session"}},
		{"kaji create_terminal", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__create_terminal"}},
		{"kaji pull_request_create", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__pull_request_create"}},
		{"kaji bot_create_item", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_create_item"}},
		{"kaji bot_write_memory", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_write_memory"}},
		{"kaji browser_read", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__browser_read"}},
		{"kaji browser_click", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__browser_click"}},
		{"other server bot_suggest", protocol.SessionPermissionRequest{ToolName: "mcp__other__bot_suggest"}},
		{"bare bot_suggest", protocol.SessionPermissionRequest{ToolName: "bot_suggest"}},
		{"external mcp write", protocol.SessionPermissionRequest{ToolName: "mcp__github__create_issue"}},
		{"edit file", protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: filepath.Join(dir, "go.mod")}},
		{"write file", protocol.SessionPermissionRequest{ToolName: "Write", FilePath: filepath.Join(dir, "new.go")}},
		{"network fetch", protocol.SessionPermissionRequest{ToolName: "WebFetch", Input: map[string]any{"url": "https://example.com"}}},
		{"credential read", protocol.SessionPermissionRequest{ToolName: "Read", FilePath: filepath.Join(dir, ".env")}},
		{"bash write", protocol.SessionPermissionRequest{ToolName: "Bash", Command: "touch notes.txt"}},
		{"bash delete", protocol.SessionPermissionRequest{ToolName: "Bash", Command: "rm -rf build"}},
		{"bash git commit", protocol.SessionPermissionRequest{ToolName: "Bash", Command: "git commit -m x"}},
		{"bash cat env", protocol.SessionPermissionRequest{ToolName: "Bash", Command: "cat .env"}},
		{"bash go test", protocol.SessionPermissionRequest{ToolName: "Bash", Command: "go test ./..."}},
	} {
		check(tc.name, tc.req, protocol.PermissionDeny)
	}

	// If a user replaces the "kaji" MCP server with their own, mcp__kaji__bot_suggest is denied.
	mgr.SetSharedMcpServers(func(string, string) map[string]protocol.McpServerConfig {
		return map[string]protocol.McpServerConfig{KajiMCPServerName: {Type: "http", URL: "http://example.com/mcp"}}
	})
	check("spoofed kaji server bot_suggest", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_suggest"}, protocol.PermissionDeny)
	check("spoofed kaji server git_status", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__git_status"}, protocol.PermissionDeny)

	// Without RuntimeTools MCPURL configured, mcp__kaji__bot_suggest is denied.
	mgr.SetSharedMcpServers(nil)
	mgr.SetRuntimeTools(RuntimeTools{})
	check("unconfigured runtime tools bot_suggest", protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_suggest"}, protocol.PermissionDeny)
}

func TestLookAroundToolHooksCanStillBlockBotSuggest(t *testing.T) {
	prov := &mcpRecordingProvider{recordingProvider: recordingProvider{id: "plain"}}
	mgr, _ := newRewindTestManager(t, prov)
	mgr.SetRuntimeTools(RuntimeTools{MCPURL: "http://127.0.0.1:6767" + KajiMCPPath})
	mgr.SetToolHooks(func() providers.ToolHooks {
		return providers.ToolHooks{
			Hooks: []protocol.ToolHook{{
				ID:      "block-suggest",
				When:    protocol.ToolHookBefore,
				Tools:   "mcp__kaji__bot_suggest",
				Command: "echo 'blocked by policy' >&2; exit 2",
			}},
		}
	})

	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd: t.TempDir(),
		Config: protocol.SessionConfig{
			Provider:        "plain",
			Mode:            protocol.SessionModePlan,
			InjectKajiTools: true,
			Labels: map[string]string{
				"kaji.bot_id":   "bot-1",
				"kaji.bot_role": "look_around",
			},
		},
		Prompt: "scan",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	turn := prov.lastTurn()

	resp, err := turn.AskPermissionResponse(t.Context(), protocol.SessionPermissionRequest{ToolName: "mcp__kaji__bot_suggest"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Decision != protocol.PermissionDeny || !strings.Contains(resp.Message, "blocked by policy") {
		t.Fatalf("expected before hook to block bot_suggest, got %+v", resp)
	}
}
