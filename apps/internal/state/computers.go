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

// unsavedHosts are the computers the app has a connection to without having saved them: the active one, and the one it entered the fleet by (tracked).
func (s *AppState) unsavedHosts() []HostEntry {
	var out []HostEntry
	if h, ok := s.unsavedHost(); ok {
		out = append(out, h)
	}
	if e := s.entries.host; e.ID != "" && e.ID != s.ActiveHostID.Get() && !slices.ContainsFunc(s.Hosts.Get(), func(h HostEntry) bool { return h.ID == e.ID }) {
		out = append(out, e)
	}
	return out
}

// activeReturning reports whether the active computer, which the app has no connection to, was online a moment ago (tracked): its connection dropped, or the app has just come to it from another one of the fleet that had it online. A first dial, which Regaining covers as well, says nothing of the kind.
func (s *AppState) activeReturning() bool {
	lost, carried := s.LostAt.Get(), s.carried.Get()
	return s.regaining.Get() && (!lost.IsZero() || carried != nil && s.enteredOnline)
}

// OnlineComputers counts the computers of the fleet that are online, by the same rule as Node.Online (tracked).
func (s *AppState) OnlineComputers() int {
	n := 0
	if s.ShownStatus() == "connected" || s.activeReturning() {
		n++
	}
	for _, h := range s.RemoteHosts() {
		if h.Status != RemoteOffline {
			n++
		}
	}
	return n
}

// LinkedBy is the name of the computer Through whose link leads to n (tracked).
func (s *AppState) LinkedBy(n Node) string {
	for _, h := range append(slices.Clone(s.Hosts.Get()), s.unsavedHosts()...) {
		if h.ID == n.Through {
			return cmp.Or(ReadableHostName(h.Name, h.URL), h.ID)
		}
	}
	return n.Through
}

// Computers is every computer the app can show, each once: the saved ones, then by name the others of the fleet, which it opens through the one it entered by (tracked).
func (s *AppState) Computers() []HostEntry {
	saved, hubs := s.Hosts.Get(), s.linkedHosts()
	active, self, remotes := s.ActiveHostID.Get(), s.ServerInfo.Get().ServerID, s.RemoteSessions.Get()
	out := append(slices.Clone(saved), s.unsavedHosts()...)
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
			out = append(out, s.hubHostEntry(c.ConnectedHost))
		}
	}
	slices.SortStableFunc(out[len(saved):], func(a, b HostEntry) int { return cmp.Compare(a.Name, b.Name) })
	return out
}
