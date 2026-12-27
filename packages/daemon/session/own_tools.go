//go:build !js

package session

import (
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// toolsWithoutQuestion are the tools of the daemon's own MCP server that a session uses without asking the user in any mode. They only show something in Kaji: they reach no file, no command, no other session and nothing outside. See .agents/notes/implemented/bug-fix/2026-12-27-workers-report-and-paint-without-asking.md.
var toolsWithoutQuestion = []string{"report_progress", "canvas_look", "canvas_draw"}

// needsNoQuestion reports whether req is for one of toolsWithoutQuestion. A user's own server may have the name of the daemon's, and then its tools are asked for like any other.
func (m *Manager) needsNoQuestion(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) bool {
	tool, own := strings.CutPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__")
	if !own || !slices.Contains(toolsWithoutQuestion, tool) {
		return false
	}
	m.orch.mu.RLock()
	mcpURL := m.orch.tools.MCPURL
	m.orch.mu.RUnlock()
	return mcpURL != "" && strings.HasPrefix(m.turnMcpServers(snap)[KajiMCPServerName].URL, mcpURL+"?")
}
