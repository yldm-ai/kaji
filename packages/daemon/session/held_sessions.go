//go:build !js

package session

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WithoutHeldSessions leaves the conversations out of list that a session here already goes on with, so that none is imported twice.
func (m *Manager) WithoutHeldSessions(list []protocol.ProviderSessionSummary) []protocol.ProviderSessionSummary {
	type key struct{ provider, id string }
	held := make(map[key]bool)
	m.mu.RLock()
	reg := m.registry
	sessions := make([]*liveSession, 0, len(m.sessions))
	for _, la := range m.sessions {
		sessions = append(sessions, la)
	}
	m.mu.RUnlock()
	for _, la := range sessions {
		la.mu.Lock()
		if p := la.snap.Persistence; p != nil {
			held[key{reg.SessionLister(p.Provider), p.ProviderSessionID}] = true
		}
		la.mu.Unlock()
	}
	return slices.DeleteFunc(list, func(s protocol.ProviderSessionSummary) bool { return held[key{s.Provider, s.ProviderSessionID}] })
}
