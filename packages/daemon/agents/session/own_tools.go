//go:build !js

package session

import (
	"cmp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toolsWithoutQuestion are the tools of the daemon's own MCP server that a session uses without asking the user in any mode. They only report, paint, or propose a non-executing suggestion in Kaji: they reach no file, no command, no other session and nothing outside. See .agents/notes/implemented/bug-fix/2026-12-27-workers-report-and-paint-without-asking.md.
var toolsWithoutQuestion = []string{"report_progress", "canvas_look", "canvas_draw", "bot_suggest"}

const lookAroundDenyMsg = "Look Around is strictly read-only; propose actions via bot_suggest instead."

// needsNoQuestion reports whether req is for one of toolsWithoutQuestion. A user's own server may have the name of the daemon's, and then its tools are asked for like any other.
func (m *Manager) needsNoQuestion(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) bool {
	tool, own := strings.CutPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__")
	return own && slices.Contains(toolsWithoutQuestion, tool) && m.ownServer(snap)
}

// listsWithoutQuestion are the tools of the daemon's own MCP server that a bot uses without a question when the person it answers could approve them. They only list what there is: none returns the contents of a file or a conversation, a secret, a setting or a terminal. A tool that is added later asks until it is added here.
var listsWithoutQuestion = []string{"list_hosts", "list_labels", "list_sessions", "list_workspaces"}

// ListsWithoutQuestion reports whether the daemon's tool of that name is one of listsWithoutQuestion.
func ListsWithoutQuestion(tool string) bool { return slices.Contains(listsWithoutQuestion, tool) }

// askerMayList reports whether req only lists something and the person whom the turn answers may approve requests, so that they would only approve their own question. auto_approve: off keeps these questions too.
func (m *Manager) askerMayList(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) bool {
	tool, own := strings.CutPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__")
	if !own || !ListsWithoutQuestion(tool) {
		return false
	}
	m.orch.mu.RLock()
	tools := m.orch.tools
	m.orch.mu.RUnlock()
	return tools.ApprovesLowRisk != nil && tools.ApprovesLowRisk() && tools.AskerDecides != nil && tools.AskerDecides(snap) && m.ownServer(snap)
}

// ownServer reports whether the session's server with the name of the daemon's is the daemon's.
func (m *Manager) ownServer(snap protocol.SessionSnapshot) bool {
	m.orch.mu.RLock()
	mcpURL := m.orch.tools.MCPURL
	m.orch.mu.RUnlock()
	return mcpURL != "" && strings.HasPrefix(m.turnMcpServers(snap)[KajiMCPServerName].URL, mcpURL+"?")
}

// lookAroundPermissionDecision settles permission requests for an unattended Look Around scan without blocking for user input: Kaji's own bot_suggest and non-browser read tools, non-credential file reads, and strictly read-only shell commands are allowed; everything else is denied.
func (m *Manager) lookAroundPermissionDecision(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) protocol.PermissionResponseRequest {
	resp := protocol.PermissionResponseRequest{
		SessionID:    cmp.Or(req.SessionID, snap.ID),
		PermissionID: req.ID,
		Decision:     protocol.PermissionDeny,
		Message:      lookAroundDenyMsg,
	}
	if m.lookAroundAllows(snap, req) {
		resp.Decision = protocol.PermissionAllowOnce
		resp.Message = ""
	}
	return resp
}

func (m *Manager) lookAroundAllows(snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest) bool {
	if tool, own := strings.CutPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__"); own {
		if !m.ownServer(snap) {
			return false
		}
		if tool == "bot_suggest" {
			return true
		}
		m.orch.mu.RLock()
		reads := m.orch.tools.Reads
		m.orch.mu.RUnlock()
		return reads != nil && reads(tool)
	}
	a := autoreview.FromRequest(req, snap.Cwd)
	switch a.Kind {
	case autoreview.KindRead:
		return autoreview.Classify(a, nil).Outcome == autoreview.Allow
	case autoreview.KindShell:
		kind, reads := autoreview.Reads(req, snap.Cwd)
		return kind == autoreview.KindShell && reads
	default:
		return false
	}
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
