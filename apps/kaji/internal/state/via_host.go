package state

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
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
	entry := s.ActiveHostID.GetUntracked()
	if d := s.dialed.GetUntracked(); d.ID == entry && d.Transport == protocol.SessionTransportVia {
		entry = d.Via
	}
	return HostEntry{ID: h.ID, Name: h.Name, Transport: protocol.SessionTransportVia, Via: entry, ServerID: server}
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
