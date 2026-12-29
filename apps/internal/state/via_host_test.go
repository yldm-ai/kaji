//go:build !js && !ios && !android

package state

import (
	"cmp"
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
		SelfEntry:     func() string { return self.Load().(string) },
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
		mountTestPages(phone)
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
		// The list of computers holds the fleet from everywhere, each computer once.
		app.WaitUntil(30*time.Second, func() bool {
			servers := map[string]bool{}
			all := core.Untracked(phone.Scope, phone.Computers)
			for _, h := range all {
				servers[cmp.Or(h.ServerID, h.ID)] = true
			}
			return len(all) == 3 && servers[entry.ServerID()] && servers[others[0]] && servers[others[1]] && len(core.Untracked(phone.Scope, phone.Nodes.List)) == 3
		})
	}
	if len(phone.Hosts.GetUntracked()) != 1 || phone.lastHost.GetUntracked() != saved {
		t.Errorf("the phone saved %+v", phone.Hosts.GetUntracked())
	}

	// A session pressed before the phone knows again which computers this one is linked to opens once it does.
	app.Post(func() {
		e, _ := shown(others[0])
		phone.HubHosts.Set(nil)
		phone.RemoteSessions.Set(map[string]RemoteHost{})
		if e.Known = false; !list.Open(e) {
			t.Errorf("%s is not opened while the linked computers are read", e.HostName)
		}
		phone.RefreshTunnelsAndHub()
	})
	app.WaitUntil(30*time.Second, func() bool { return phone.SelectedSessionID.GetUntracked() == sessions[others[0]] })
	app.WaitUntil(30*time.Second, whole)
	// Only a phone that has read the linked computers can refuse one, and it reads them again now and then.
	app.WaitUntil(30*time.Second, func() bool {
		if phone.ConnStatus.GetUntracked() != "connected" || phone.HubHosts.GetUntracked() == nil {
			return false
		}
		if e, _ := shown(others[1]); list.Open(SessionEntry{ServerID: "kaji-unknown", ID: e.ID}) {
			t.Error("a computer that nobody leads to is opened")
		}
		return true
	})
	app.Settle()
}

// waitForThePhone waits until each of the computers knows the phone that another one of their fleet was paired with. They hear of it a moment later, and only then let it in.
func waitForThePhone(t *testing.T, computers []*client.Client) {
	t.Helper()
	end := time.Now().Add(20 * time.Second)
	for _, c := range computers {
		for {
			known, err := c.ListPrincipals(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(known) > 0 {
				break
			}
			if time.Now().After(end) {
				t.Fatal("a computer of the fleet never heard of the phone")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// The computer that the phone was paired with goes away. The phone keeps the fleet, whether it showed that computer or another one through it.
func TestAPhoneKeepsTheFleetWithoutItsComputer(t *testing.T) {
	for name, linked := range map[string]bool{"on the computer itself": false, "on another one": true} {
		t.Run(name, func(t *testing.T) {
			entry, owner := startFleetDaemon(t)
			sessions := map[string]string{}   // by serverId
			workspaces := map[string]string{} // by serverId
			var shows string
			var others []*client.Client
			for _, name := range []string{"Studio", "Build box"} {
				d, own := startFleetDaemon(t)
				others = append(others, own)
				workspaces[d.ServerID()], sessions[d.ServerID()] = startTalk(t, own)
				if _, err := owner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: d.WSURL()}); err != nil {
					t.Fatal(err)
				}
				shows = d.ServerID()
			}
			inv, err := entry.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
			if err != nil {
				t.Fatal(err)
			}
			phone, app := startPairingPhone(t)
			app.Post(func() {
				mountTestPages(phone)
				_ = phone.AddHostFromPairing(inv.Link, "Laptop")
			})
			app.WaitUntil(20*time.Second, func() bool {
				return phone.ConnStatus.GetUntracked() == "connected" && len(phone.fleetEntriesByHost()[entry.ServerID()]) == 2
			})
			waitForThePhone(t, others)
			if linked {
				app.Post(func() {
					h, _ := phone.connectedHost(shows)
					phone.ConnectToHubHost(h)
				})
				app.WaitUntil(20*time.Second, func() bool {
					return phone.ConnStatus.GetUntracked() == "connected" && phone.ServerInfo.GetUntracked().ServerID == shows
				})
			}

			entry.Close()
			var there string
			app.WaitUntil(40*time.Second, func() bool {
				there = phone.ServerInfo.GetUntracked().ServerID
				return phone.ConnStatus.GetUntracked() == "connected" && sessions[there] != ""
			})
			if linked && there != shows {
				t.Errorf("the phone left %s for %s", shows, there)
			}
			app.WaitUntil(40*time.Second, func() bool {
				listed := map[string]bool{}
				for _, a := range phone.Sessions.GetUntracked() {
					listed[a.ID] = true
				}
				for _, h := range core.Untracked(phone.Scope, phone.RemoteHosts) {
					for _, a := range h.Sessions {
						listed[a.ID] = h.Status == RemoteOnline
					}
				}
				for _, id := range sessions {
					if !listed[id] {
						return false
					}
				}
				return true
			})
			if saved := phone.Hosts.GetUntracked(); len(saved) != 1 || saved[0].ID != entry.ServerID() {
				t.Errorf("the phone saved %+v", saved)
			}

			// Each computer is listed once, also the one that the phone entered by, and a press on what waits there leads to it.
			app.WaitUntil(20*time.Second, func() bool { return len(core.Untracked(phone.Scope, phone.Computers)) == 3 })
			app.Post(func() {
				for _, h := range core.Untracked(phone.Scope, phone.RemoteHosts) {
					if ws := workspaces[h.ServerID]; ws != "" {
						phone.OpenRemoteAttention(h.ID, ws)
						return
					}
				}
				t.Error("the phone lists no other computer")
			})
			app.WaitUntil(30*time.Second, func() bool {
				now := phone.ServerInfo.GetUntracked().ServerID
				return phone.ConnStatus.GetUntracked() == "connected" && now != there && sessions[now] != "" && phone.SelectedWorkspaceID.GetUntracked() == workspaces[now]
			})

			// Without the pairing there is no way in any more.
			app.Post(func() { phone.RemoveHost(entry.ServerID()) })
			app.WaitUntil(10*time.Second, func() bool {
				return phone.Client() == nil && phone.ActiveHostID.GetUntracked() == "" && len(phone.fleetEntriesByHost()) == 0
			})
		})
	}
}

// A cloud node is linked to no other computer. The phone that shows one still lists and opens the sessions of all, through the computer it is paired with.
func TestAPhoneGoesOnFromACloudNode(t *testing.T) {
	entry, owner := startFleetDaemon(t)
	_, first := startTalk(t, owner)
	sessions := map[string]string{entry.ServerID(): first} // by serverId
	var others []string
	for _, h := range []protocol.ConnectedHost{{Name: "Studio"}, {ID: "cloud-1", Name: "Node"}} {
		d, own := startFleetDaemon(t)
		_, sessions[d.ServerID()] = startTalk(t, own)
		others = append(others, d.ServerID())
		h.URL = d.WSURL()
		if _, err := owner.AddHubHost(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	studio, node := others[0], others[1]
	inv, err := entry.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	phone, app := startPairingPhone(t)
	var list *SessionList
	app.Post(func() {
		mountTestPages(phone)
		phone.WatchPendingSessionLinks(phone.Scope)
		_ = phone.AddHostFromPairing(inv.Link, "Laptop")
		list = NewSessionList(phone.Scope, phone, func() bool { return true })
	})
	shown := func(server string) (SessionEntry, bool) {
		all := list.Entries.GetUntracked()
		i := slices.IndexFunc(all, func(e SessionEntry) bool { return e.ServerID == server && e.ID == sessions[server] })
		if i < 0 {
			return SessionEntry{}, false
		}
		return all[i], all[i].Known && !all[i].Offline
	}
	// From the entry to the node, on to the Studio, back to the node and to the entry.
	for _, server := range []string{node, studio, node, entry.ServerID()} {
		app.WaitUntil(30*time.Second, func() bool {
			for server := range sessions {
				if _, ok := shown(server); !ok {
					return false
				}
			}
			return len(core.Untracked(phone.Scope, phone.Computers)) == 3 && len(core.Untracked(phone.Scope, phone.Nodes.List)) == 3
		})
		app.Post(func() {
			if e, _ := shown(server); !list.Open(e) {
				t.Errorf("%s is not opened", e.HostName)
			}
		})
		app.WaitUntil(30*time.Second, func() bool {
			return phone.ConnStatus.GetUntracked() == "connected" && phone.ServerInfo.GetUntracked().ServerID == server && phone.SelectedSessionID.GetUntracked() == sessions[server]
		})
		if server != node {
			continue
		}
		app.WaitUntil(30*time.Second, func() bool {
			return phone.HubHosts.GetUntracked() != nil && len(core.Untracked(phone.Scope, phone.linkedHosts)) > 0
		})
		if own := phone.HubHosts.GetUntracked(); len(own) != 0 {
			t.Errorf("the node is linked to %+v", own)
		}
		for _, n := range core.Untracked(phone.Scope, phone.Nodes.List) {
			if by := core.Untracked(phone.Scope, func() string { return phone.LinkedBy(n) }); n.ServerID == studio && by != "Laptop" {
				t.Errorf("%s is linked by %q", n.Name, by)
			}
		}
	}
	app.Settle()
}
