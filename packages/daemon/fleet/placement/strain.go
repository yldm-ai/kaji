//go:build !js

package placement

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// strainLoad is the load average per core from which a machine is overloaded whatever its CPU reading says.
	strainLoad = 2
	// reliefScore is how much of its caps a machine may use to get a session from an overloaded one. It stays well below full, so that the session does not have to leave again.
	reliefScore = 0.75
)

// Overloaded reports whether a machine has more at work than it can take, so that a session should leave it. A full disk does not count, since a session that leaves keeps its worktree there, nor does a machine that somebody closed: its sessions are to end there.
func Overloaded(h *protocol.PlacementHost) bool {
	l := h.Load
	if l == nil || l.Running == 0 || l.Caps.KeepSessions {
		return false
	}
	switch h.Reason {
	case protocol.PlacementCPU, protocol.PlacementMemory:
		return true
	case "", protocol.PlacementNoSlot, protocol.PlacementSessions:
		return l.LoadPerCore() >= strainLoad
	}
	return false
}

// Relieves reports whether a machine that takes work has enough room for a session of an overloaded one.
func Relieves(l *protocol.HostLoad) bool {
	return l.Slots != nil && *l.Slots > 0 && l.Score <= reliefScore && l.LoadPerCore() < 1
}

// Strain remembers since when hosts are overloaded. The zero value is ready.
type Strain struct {
	since map[string]time.Time
	// quiet is until when a host is left alone.
	quiet map[string]time.Time
}

// Observe takes the state of all hosts and returns those overloaded for at least hold, the longest first. Hosts it does not list start anew.
func (s *Strain) Observe(hosts []protocol.PlacementHost, now time.Time, hold time.Duration) (out []protocol.PlacementHost) {
	since := make(map[string]time.Time, len(s.since))
	for _, h := range hosts {
		if !Overloaded(&h) {
			continue
		}
		at, ok := s.since[h.ID]
		if !ok {
			at = now
		}
		since[h.ID] = at
		if now.Sub(at) < hold || now.Before(s.quiet[h.ID]) {
			continue
		}
		i := len(out)
		for i > 0 && at.Before(since[out[i-1].ID]) {
			i--
		}
		out = append(out[:i], append([]protocol.PlacementHost{h}, out[i:]...)...)
	}
	s.since = since
	return out
}

// Leave leaves a host alone until the given time, as what was done for it takes a while to show.
func (s *Strain) Leave(id string, until time.Time) {
	if s.quiet == nil {
		s.quiet = map[string]time.Time{}
	}
	s.quiet[id] = until
}
