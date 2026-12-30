//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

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
