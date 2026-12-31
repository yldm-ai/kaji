//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestABotListsWithoutAskingWhoMayApprove has the turn answer a person who may approve its requests.
func TestABotListsWithoutAskingWhoMayApprove(t *testing.T) {
	r := newRuleTest(t, protocol.SessionModeDefault)
	policy, decides := true, true
	r.mgr.SetRuntimeTools(RuntimeTools{
		MCPURL:          "http://127.0.0.1:6767" + KajiMCPPath,
		ApprovesLowRisk: func() bool { return policy },
		AskerDecides:    func(snap protocol.SessionSnapshot) bool { return decides && snap.ID == r.id },
	})
	for tool, want := range map[string]bool{
		"mcp__kaji__list_hosts":           false,
		"mcp__kaji__list_sessions":        false,
		"mcp__kaji__list_workspaces":      false,
		"mcp__kaji__list_labels":          false,
		"mcp__kaji__get_session_activity": true,
		"mcp__kaji__read_session":         true,
		"mcp__kaji__capture_terminal":     true,
		"mcp__kaji__list_terminals":       true,
		"mcp__kaji__create_session":       true,
		"mcp__kaji__list_tomorrow":        true,
		"mcp__other__list_sessions":       true,
		"list_sessions":                   true,
		"Read":                            true,
	} {
		r.wantAsked(tool+":", want)
	}
	decides = false
	r.wantAsked("mcp__kaji__list_sessions:", true)
	decides, policy = true, false
	r.wantAsked("mcp__kaji__list_sessions:", true)
}

func TestReportsAndPaintingAskNobody(t *testing.T) {
	for _, mode := range []string{protocol.SessionModeDefault, protocol.SessionModeAuto} {
		t.Run(mode, func(t *testing.T) {
			r := newRuleTest(t, mode)
			// Without a server of the daemon the name says nothing about who runs the tool.
			r.wantAsked("mcp__kaji__canvas_draw:", true)

			r.mgr.SetRuntimeTools(RuntimeTools{MCPURL: "http://127.0.0.1:6767" + KajiMCPPath})
			for tool, want := range map[string]bool{
				"mcp__kaji__canvas_draw":     false,
				"mcp__kaji__canvas_look":     false,
				"mcp__kaji__report_progress": false,
				"mcp__kaji__bot_suggest":     false,
				"mcp__kaji__bot_create_item": true,
				"mcp__kaji__create_session":  true,
				"mcp__kaji__canvas_draw_all": true,
				"mcp__other__canvas_draw":    true,
				"mcp__other__bot_suggest":    true,
				"canvas_draw":                true,
				"bot_suggest":                true,
			} {
				r.wantAsked(tool+":", want)
			}

			r.mgr.SetSharedMcpServers(func(string, string) map[string]protocol.McpServerConfig {
				return map[string]protocol.McpServerConfig{KajiMCPServerName: {Type: "http", URL: "http://example.com/mcp"}}
			})
			r.wantAsked("mcp__kaji__canvas_draw:", true)
			r.wantAsked("mcp__kaji__bot_suggest:", true)
		})
	}
}
