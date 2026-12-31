package state

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// ConnectToHubHost makes a computer that the active one is linked to the active one.
func (s *AppState) ConnectToHubHost(h protocol.ConnectedHost) {
	s.ConnectHost(s.hubHostEntry(h))
	s.NotifyInfo(locales.HostSwitched(s.Scope, h.Name))
}

// hubHostEntry is the entry the app connects with to computer h, which the active one is linked to: the saved one when the app has a connection of its own to h, else one through the computer it entered by. Only that one is known to be in reach of the app, as an address in the list is one for the daemons.
func (s *AppState) hubHostEntry(h protocol.ConnectedHost) HostEntry {
	server := cmp.Or(h.ServerID, h.ID)
	remotes := s.RemoteSessions.GetUntracked()
	for _, e := range s.Hosts.GetUntracked() {
		if r, ok := remotes[e.ID]; ok && !r.Hub && r.Status != RemoteOffline && r.ServerID == server {
			return e
		}
	}
	return HostEntry{ID: h.ID, Name: h.Name, Transport: protocol.SessionTransportVia, Via: cmp.Or(s.activeVia(), s.ActiveHostID.GetUntracked()), ServerID: server}
}

// linkedHost is a computer that a daemon is linked to: the active one, or the one with the ID through.
type linkedHost struct {
	protocol.ConnectedHost
	through string
}

// linkedHosts are the computers the active one is linked to, then those that only the computer it is reached through is linked to (tracked). A cloud node knows no other computer, and the app still reaches them all through the one it entered by. The same goes for a computer that the active one calls away and the entry online: some computers cannot sign in to the others, or lost the control computer.
func (s *AppState) linkedHosts() []linkedHost {
	own, more := s.HubHosts.Get(), s.entryLinks.Get()
	if len(own) == 0 && len(more) == 0 {
		return nil
	}
	out := make([]linkedHost, 0, len(own)+len(more))
	seen := make(map[string]bool, 2*len(own)+1)
	online := make(map[string]bool, len(more))
	for _, h := range more {
		if h.ServerID != "" && !h.Disabled && h.Status == "online" {
			online[h.ServerID] = true
		}
	}
	for _, h := range own {
		if !h.Disabled && h.Status != "online" && online[h.ServerID] {
			continue
		}
		out = append(out, linkedHost{ConnectedHost: h})
		seen[h.ID], seen[h.ServerID] = true, true
	}
	if len(more) == 0 {
		return out
	}
	entry := s.dialed.Get().Via
	seen[s.ServerInfo.Get().ServerID] = true
	for _, h := range more {
		if h.ServerID != "" && !seen[h.ID] && !seen[h.ServerID] {
			out = append(out, linkedHost{ConnectedHost: h, through: entry})
		}
	}
	return out
}

// fleetHosts are linkedHosts, and between leaving one computer of the fleet and the list of the next one those that were known before (tracked). No request goes to these (asks): their link is one of the computer that the app has left.
func (s *AppState) fleetHosts() []linkedHost {
	if s.carrying() {
		return s.carried.Get()
	}
	return s.linkedHosts()
}

// carrying reports whether fleetHosts are those known before the app went on to the active computer (tracked).
func (s *AppState) carrying() bool { return s.HubHosts.Get() == nil && len(s.carried.Get()) > 0 }

// asks reports whether the app can ask h for something by itself (tracked): it is not offline, and the daemon that leads to it has listed it.
func (s *AppState) asks(h RemoteHost) bool {
	return h.Status != RemoteOffline && !(h.Hub && s.carrying())
}

// carryFleet returns what fleetHosts lists while the app goes from the active computer, which is left, on to host id: the other computers, whose links count as being opened again, as nobody has said that they are away. It returns nil when id is not known to be in the same fleet.
func (s *AppState) carryFleet(id string, left RemoteHost) []linkedHost {
	if id == "" {
		return nil
	}
	known := core.Untracked(s.Scope, s.fleetHosts)
	saved, _ := s.savedHost(id)
	server := cmp.Or(s.RemoteSessions.GetUntracked()[id].ServerID, saved.server(), id)
	is := func(h linkedHost) bool { return h.ID == id || h.ServerID != "" && h.ServerID == server }
	// After a start the app knows the others only from its copy, which leaves out those without workspaces, but it still has the entries of the computer it is paired with.
	if !slices.ContainsFunc(known, is) && !s.isFleetEntry(server) {
		return nil
	}
	out := make([]linkedHost, 0, len(known)+1)
	for _, h := range known {
		if is(h) || h.Disabled {
			continue
		}
		if h.Status == "online" {
			h.Status = "connecting"
		}
		out = append(out, h)
	}
	if left.Hub {
		out = append(out, linkedHost{ConnectedHost: protocol.ConnectedHost{ID: left.ID, Name: left.Name, ServerID: left.ServerID, Status: "connecting"}})
	}
	return out
}

// LinkedURL is where the daemon that leads to h reaches it, "" for a computer that the app reaches by itself (tracked).
func (s *AppState) LinkedURL(h HostEntry) string {
	if h.Transport != protocol.SessionTransportVia {
		return ""
	}
	for _, l := range s.linkedHosts() {
		if l.ID == h.ID || h.ServerID != "" && l.ServerID == h.ServerID {
			return l.URL
		}
	}
	return ""
}

// activeVia is the ID of the computer that the active one is reached through, "" when the app is connected to it directly.
func (s *AppState) activeVia() string {
	if d := s.dialed.GetUntracked(); d.ID == s.ActiveHostID.GetUntracked() && d.Transport == protocol.SessionTransportVia {
		return d.Via
	}
	return ""
}

// setEntryLinks records the computers that host id is linked to when the active one is reached through it.
func (s *AppState) setEntryLinks(id string, hosts []protocol.ConnectedHost) {
	if id != "" && id == s.activeVia() {
		s.entryLinks.Set(hosts)
	}
}

// pushEntryLinks is setEntryLinks for a list that host id sent by itself, which is newer than one that is being read.
func (s *AppState) pushEntryLinks(id string, hosts []protocol.ConnectedHost) {
	if id != "" && id == s.activeVia() {
		s.entryLinkPushes++
		s.setEntryLinks(id, hosts)
	}
}

// knownHosts is the list of a daemon that answered, which is not nil when it is linked to none.
func knownHosts(hosts []protocol.ConnectedHost) []protocol.ConnectedHost {
	if hosts == nil {
		return []protocol.ConnectedHost{}
	}
	return hosts
}

// linkClient is the connection to the daemon whose link leads to connected host h, nil while there is none.
func (s *AppState) linkClient(h RemoteHost) *client.Client {
	if h.Through != "" {
		return s.hostClient(h.Through)
	}
	return s.Client()
}

// viaDialer opens a session with host through the daemon of the computer host.Via, once the app is connected to that one: it is dialed anew in the background when the app leaves it for host.
func (s *AppState) viaDialer(host HostEntry) func(context.Context) (relay.Transport, error) {
	return func(ctx context.Context) (relay.Transport, error) {
		for {
			if cl := s.hostClient(host.Via); cl != nil {
				return client.RouteDialer(cl, host.ServerID)(ctx)
			}
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("the computer that leads to %s does not answer: %w", host.Name, ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}
