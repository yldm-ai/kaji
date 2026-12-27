//go:build !js && !ios && !android

package state

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startFleetDaemon starts a computer that tells the others of its fleet its address, which daemons do not do for one on the loopback interface.
func startFleetDaemon(t *testing.T) (*server.Daemon, *client.Client) {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	var self atomic.Value
	self.Store("")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Fleet: &server.FleetOptions{
		SelfAddresses: func(protocol.ConnectedHost) []string { return []string{self.Load().(string)} },
		ShareAddress:  func(h protocol.ConnectedHost) string { return h.URL },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	self.Store(d.WSURL())
	owner := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	if err := owner.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	return d, owner
}

// A phone that is paired with one computer shows and opens the sessions of all, though it cannot reach the others itself.
func TestAPhoneOpensTheFleetThroughOneComputer(t *testing.T) {
	entry, owner := startFleetDaemon(t)
	_, first := startTalk(t, owner)
	sessions := map[string]string{entry.ServerID(): first} // by serverId
	var others []string
	for _, name := range []string{"Studio", "Build box"} {
		d, own := startFleetDaemon(t)
		_, sessions[d.ServerID()] = startTalk(t, own)
		others = append(others, d.ServerID())
		if _, err := owner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: d.WSURL()}); err != nil {
			t.Fatal(err)
		}
	}
	inv, err := entry.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	phone, app := startPairingPhone(t)
	app.Post(func() {
		MountTestPages(phone)
		phone.WatchPendingSessionLinks(phone.Scope)
		_ = phone.AddHostFromPairing(inv.Link, "Laptop")
	})
	app.WaitUntil(20*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	saved := phone.ActiveHostID.GetUntracked()

	var list *SessionList
	app.Post(func() { list = NewSessionList(phone.Scope, phone, func() bool { return true }) })
	shown := func(server string) (e SessionEntry, ok bool) {
		all := list.Entries.GetUntracked()
		i := slices.IndexFunc(all, func(e SessionEntry) bool { return e.ServerID == server && e.ID == sessions[server] })
		if i < 0 {
			return e, false
		}
		return all[i], all[i].Known && !all[i].Offline
	}
	whole := func() bool {
		for server := range sessions {
			if _, ok := shown(server); !ok {
				return false
			}
		}
		return len(list.Entries.GetUntracked()) == len(sessions) && len(core.Untracked(phone.Scope, list.Missing)) == 0
	}
	app.WaitUntil(30*time.Second, func() bool { return list != nil && whole() })

	// From the entry to a second computer, on to the third and back.
	for _, server := range []string{others[0], others[1], entry.ServerID()} {
		app.Post(func() {
			if e, _ := shown(server); !list.Open(e) {
				t.Errorf("%s is not opened", e.HostName)
			}
		})
		app.WaitUntil(30*time.Second, func() bool {
			return phone.ConnStatus.GetUntracked() == "connected" && phone.ServerInfo.GetUntracked().ServerID == server && phone.SelectedSessionID.GetUntracked() == sessions[server]
		})
		host, access := phone.DialedHost(), phone.ServerInfo.GetUntracked().Access
		if server == entry.ServerID() {
			if host.ID != saved || host.Via != "" {
				t.Errorf("the way back leads through %+v", host)
			}
		} else if host.Via != saved || core.Untracked(phone.Scope, phone.ActiveHostName) != host.Name {
			t.Errorf("%s is reached as %+v", core.Untracked(phone.Scope, phone.ActiveHostName), host)
		}
		if access == nil || protocol.PresetFor(access.Permissions) != protocol.PresetOperator {
			t.Errorf("the phone has %+v there", access)
		}
		app.WaitUntil(30*time.Second, whole)
	}
	if len(phone.Hosts.GetUntracked()) != 1 || phone.lastHost.GetUntracked() != saved {
		t.Errorf("the phone saved %+v", phone.Hosts.GetUntracked())
	}
}
