package state

import (
	"cmp"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// unsavedHost is the computer the app shows without having saved it: another one passes the app on to it, or the app entered the fleet by it in place of its own (tracked).
func (s *AppState) unsavedHost() (HostEntry, bool) {
	id, h := s.ActiveHostID.Get(), s.dialed.Get()
	if id == "" || h.ID != id || h.Transport != protocol.SessionTransportVia && s.entries.host.ID != id {
		return HostEntry{}, false
	}
	return h, !slices.ContainsFunc(s.Hosts.Get(), func(e HostEntry) bool { return e.ID == id })
}

// Computers is every computer the app can show, each once: the saved ones, then by name the others of the fleet, which it opens through the one it entered by (tracked).
func (s *AppState) Computers() []HostEntry {
	saved, hubs := s.Hosts.Get(), s.HubHosts.Get()
	active, self, remotes := s.ActiveHostID.Get(), s.ServerInfo.Get().ServerID, s.RemoteSessions.Get()
	out := slices.Clone(saved)
	if h, ok := s.unsavedHost(); ok {
		out = append(out, h)
	}
	// The same computer has another ID in the list of each daemon, and only its serverId everywhere.
	seen := make(map[string]bool, 2*len(out)+len(hubs))
	for _, h := range out {
		seen[h.ID], seen[h.ServerID], seen[remotes[h.ID].ServerID] = true, true, true
		if h.ID == active {
			seen[self] = true
		}
	}
	delete(seen, "")
	for _, c := range hubs {
		if server := cmp.Or(c.ServerID, c.ID); !c.Disabled && !seen[server] {
			seen[server] = true
			out = append(out, s.hubHostEntry(c))
		}
	}
	slices.SortStableFunc(out[len(saved):], func(a, b HostEntry) int { return cmp.Compare(a.Name, b.Name) })
	return out
}
