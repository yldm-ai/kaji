//go:build !js

package session

import (
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toolsWithoutQuestion are the tools of the daemon's own MCP server that a session uses without asking the user in any mode. They only show something in Kaji: they reach no file, no command, no other session and nothing outside. See .agents/notes/implemented/bug-fix/2026-12-27-workers-report-and-paint-without-asking.md.
var toolsWithoutQuestion = []string{"report_progress", "canvas_look", "canvas_draw"}

// needsNoQuestion reports whether req is for one of toolsWithoutQuestion. A user's own server may have the name of the daemon's, and then its tools are asked for like any other.
func (m *Manager) needsNoQuestion(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) bool {
	tool, own := strings.CutPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__")
	return own && slices.Contains(toolsWithoutQuestion, tool) && m.ownServer(snap)
}

// ownServer reports whether the session's server with the name of the daemon's is the daemon's.
func (m *Manager) ownServer(snap protocol.SessionSnapshot) bool {
	m.orch.mu.RLock()
	mcpURL := m.orch.tools.MCPURL
	m.orch.mu.RUnlock()
	return mcpURL != "" && strings.HasPrefix(m.turnMcpServers(snap)[KajiMCPServerName].URL, mcpURL+"?")
}

// approvesLowRisk reports whether req is approved by the standing policy: the session was given its work, so nobody sits in front of it, and the request only looks at something, fetches, or runs the project's tests.
//
// Note: which sessions and requests, and why, see .agents/notes/implemented/feature/2026-12-27-low-risk-requests-do-not-wait.md.
func (m *Manager) approvesLowRisk(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) bool {
	m.orch.mu.RLock()
	tools := m.orch.tools
	m.orch.mu.RUnlock()
	if tools.ApprovesLowRisk == nil || !tools.ApprovesLowRisk() || !m.Dispatched(snap) {
		return false
	}
	if tool, own := strings.CutPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__"); own {
		return tools.Reads != nil && tools.Reads(tool) && m.ownServer(snap)
	}
	// Tests run code, which a plan is not to do.
	tests := snap.Mode == "" || snap.Mode == protocol.SessionModeDefault || snap.Mode == protocol.SessionModeAuto
	return autoreview.LowRisk(req, snap.Cwd, tests)
}
