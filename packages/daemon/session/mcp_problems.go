//go:build !js

package session

import (
	"fmt"
	"maps"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetSharedMcpProblems installs what says, by name, why shared MCP servers of a workspace will not work for its sessions.
func (m *Manager) SetSharedMcpProblems(fn func(workspaceID string) map[string]string) {
	m.mcpProblems.Store(&fn)
}

// tellMcpProblems begins a turn's account of the MCP servers that do not work and tells the session of those the daemon knows.
func (m *Manager) tellMcpProblems(la *liveSession, sink *managerSink, snap protocol.SessionSnapshot) {
	la.mu.Lock()
	la.mcpTold, la.mcpMet = la.mcpMet, nil
	la.mu.Unlock()
	problems := m.mcpProblems.Load()
	if problems == nil || !m.providerTakesMcp(snap.Provider) {
		return
	}
	m.orch.mu.Lock()
	own := m.orch.launch[snap.ID].McpServers
	m.orch.mu.Unlock()
	failed := (*problems)(snap.WorkspaceID)
	maps.DeleteFunc(failed, func(name, _ string) bool { _, replaced := own[name]; return replaced })
	sink.mcpFailed(failed)
}

// McpServerFailed tells the running turn of a session why it cannot use an MCP server.
func (m *Manager) McpServerFailed(sessionID, server, why string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	sink := la.sink
	la.mu.Unlock()
	if sink != nil {
		sink.mcpFailed(map[string]string{server: why})
	}
}

// mcpFailed adds a notice for each server that the agent goes without, once for as long as it stays so from turn to turn.
func (s *managerSink) mcpFailed(failed map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(failed)) {
		s.la.mu.Lock()
		told := s.la.mcpTold[name] || s.la.mcpMet[name]
		if s.la.mcpMet == nil {
			s.la.mcpMet = make(map[string]bool)
		}
		s.la.mcpMet[name] = true
		s.la.mu.Unlock()
		if !told {
			s.OnNotice("warning", fmt.Sprintf("The agent has no tools of the MCP server %s: %s", name, failed[name]))
		}
	}
}
