//go:build !js

package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phone pairs a device with h that has the permissions of preset.
func (h *placedHost) phone(t *testing.T, ctx context.Context, preset protocol.AccessPreset) *client.Client {
	t.Helper()
	inv, err := h.CreateInvitation(protocol.CreateInvitationRequest{Preset: preset})
	if err != nil {
		t.Fatal(err)
	}
	return dialTestClient(t, ctx, client.Options{URL: h.WSURL(), ClientType: protocol.ClientDesktop, AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
}

// TestEveryComputerOpensTheWholeFleet connects a paired phone to each of three hosts in turn.
func TestEveryComputerOpensTheWholeFleet(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	// An installation that nobody removed from the fleet and nobody reaches any more is no host for anyone.
	if err := control.store.JoinFleet("kaji-gone"); err != nil {
		t.Fatal(err)
	}
	control.conn.fleet.Exchange()
	all := map[string]*placedHost{"control": control, "a": a, "b": b}
	started := map[string]string{} // session by serverId
	for name, h := range all {
		req := h.request(waitsForever)
		req.Placement = nil
		// Somebody in front of the app is asked for a permission.
		resp, err := h.phone(t, ctx, protocol.PresetOperator).CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		started[h.ServerID()] = resp.Session.ID
		if want := protocol.SessionIDPrefix(h.ownName()); !strings.HasPrefix(resp.Session.ID, want) {
			t.Fatalf("%s session ID = %q, want host prefix %q", name, resp.Session.ID, want)
		}
	}
	// A fleet entry can locate a host-prefixed session without --on, including
	// the history and the write path. An explicitly chosen old-style ID remains
	// routable too.
	entry := control.phone(t, ctx, protocol.PresetOperator)
	remoteID := started[b.ServerID()]
	if got, err := entry.GetSession(ctx, remoteID); err != nil || got.ID != remoteID || got.ServerID != b.ServerID() {
		t.Fatalf("entry inspected remote session: %+v / %v", got, err)
	}
	if _, err := entry.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: remoteID, Limit: 20}); err != nil {
		t.Fatalf("entry read remote timeline: %v", err)
	}
	if _, err := entry.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: remoteID, Text: "from the fleet entry"}); err != nil {
		t.Fatalf("entry sent to remote session: %v", err)
	}
	for name, entry := range all {
		phone := entry.phone(t, ctx, protocol.PresetOperator)
		waitFor(t, 20*time.Second, name+" to list the sessions of all", func() bool {
			var res protocol.ControlSessionsResponse
			if err := phone.Call(ctx, protocol.MsgControlSessionsReq, protocol.ControlSessionsRequest{Brief: true}, &res); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got := map[string]string{}
			for _, s := range res.Sessions {
				got[s.ServerID] = s.SessionID
			}
			return len(res.Sessions) == 3 && got[control.ServerID()] == started[control.ServerID()] && got[a.ServerID()] == started[a.ServerID()] && got[b.ServerID()] == started[b.ServerID()]
		})
		hosts, err := phone.ListHubHosts(ctx)
		if err != nil || len(hosts) != 2 {
			t.Fatalf("%s lists the hosts %+v, %v", name, hosts, err)
		}
		for _, h := range hosts {
			var sessions []protocol.SessionSnapshot
			if err := phone.RouteCall(ctx, h.ID, protocol.MsgFetchSessionsReq, nil, &sessions); err != nil || h.Status != "online" || len(sessions) != 1 || sessions[0].ID != started[h.ServerID] {
				t.Errorf("%s has %d sessions of %+v, %v", name, len(sessions), h, err)
			}
			// What the phone may not do on its entry, it may not do elsewhere.
			if err := phone.RouteCall(ctx, h.ID, protocol.MsgControlPromoteReq, nil, nil); err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("%s let a phone manage %s: %v", name, h.Name, err)
			}
		}
	}
	legacyClient := b.phone(t, ctx, protocol.PresetOperator)
	legacy, err := legacyClient.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), SessionID: "se-legacy-fleet", Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := entry.GetSession(ctx, legacy.ID); err != nil || got.ID != legacy.ID {
		t.Fatalf("entry inspected legacy remote session: %+v / %v", got, err)
	}

	// An approval on a third host, over a whole session with it.
	phone := a.phone(t, ctx, protocol.PresetOperator)
	routed := dialTestClient(t, ctx, client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(phone, b.ServerID())}, client.EventHandlers{})
	if info := routed.ServerInfo(); info.ServerID != b.ServerID() || info.Access == nil || protocol.PresetFor(info.Access.Permissions) != protocol.PresetOperator {
		t.Fatalf("the routed session is %s with %+v", info.ServerID, info.Access)
	}
	waiting := func() []protocol.SessionPermissionRequest {
		s, err := routed.GetSession(ctx, started[b.ServerID()])
		if err != nil {
			t.Fatal(err)
		}
		return s.PendingPermissions
	}
	waitFor(t, 20*time.Second, "the request for a permission", func() bool { return len(waiting()) == 1 })
	if err := routed.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: started[b.ServerID()], PermissionID: waiting()[0].ID, Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the answer to arrive", func() bool { return len(waiting()) == 0 })

	// Without the control computer the lists stay whole but for its own sessions.
	control.Close()
	waitFor(t, 30*time.Second, "a to do without the control computer", func() bool { _, _, err := a.controlLink(); return err != nil })
	waitFor(t, 30*time.Second, "a to list the sessions of the others", func() bool {
		var res protocol.ControlSessionsResponse
		if err := phone.Call(ctx, protocol.MsgControlSessionsReq, protocol.ControlSessionsRequest{Brief: true}, &res); err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(res.Sessions, func(s protocol.ControlSessionReport) bool { return s.SessionID == started[b.ServerID()] })
	})

	// A viewer reads, and no more.
	viewer := a.phone(t, ctx, protocol.PresetViewer)
	if err := viewer.RouteCall(ctx, b.ServerID(), protocol.MsgFetchSessionsReq, nil, nil); err != nil {
		t.Errorf("a viewer lists the sessions: %v", err)
	}
	if err := viewer.RouteCall(ctx, b.ServerID(), protocol.MsgAbortSessionReq, map[string]string{"sessionId": started[b.ServerID()]}, nil); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("a viewer stopped a session: %v", err)
	}
}

// TestAnEntryGoesThroughTheControlComputer has an entry that does not reach a host itself.
func TestAnEntryGoesThroughTheControlComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	h, ok := a.conn.links.Resolve(b.ServerID())
	if !ok {
		t.Fatal("a does not know b")
	}
	h.URL = "ws://127.0.0.1:1/ws"
	if _, err := a.store.SaveConnectedHost(h); err != nil {
		t.Fatal(err)
	}
	a.conn.links.Sync()
	for name, cl := range map[string]*client.Client{"owner": a.cl, "operator": a.phone(t, ctx, protocol.PresetOperator)} {
		var projects []protocol.Project
		if err := cl.RouteCall(ctx, h.ID, protocol.MsgProjectListReq, nil, &projects); err != nil || len(projects) != 1 || projects[0].ID != b.project.ID {
			t.Errorf("%s: a request got %+v, %v", name, projects, err)
		}
		routed := dialTestClient(t, ctx, client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(cl, h.ID)}, client.EventHandlers{})
		info := routed.ServerInfo()
		if info.ServerID != b.ServerID() || protocol.PresetFor(info.Access.Permissions) != protocol.AccessPreset(name) {
			t.Errorf("%s: a session with %s and %v", name, info.ServerID, info.Access.Permissions)
		}
	}

	// A host that only the control computer has is on every list and in reach too.
	// An exchange of the fleet that is under way can bring the host back with its address, so it is taken out until it stays out.
	waitFor(t, 20*time.Second, "a to list the host that only the control computer has", func() bool {
		stored, err := a.store.ListConnectedHosts()
		if err != nil {
			t.Fatal(err)
		}
		for _, back := range stored {
			if back.ServerID != b.ServerID() {
				continue
			}
			if err := a.store.DeleteConnectedHost(back.ID); err != nil {
				t.Fatal(err)
			}
		}
		a.conn.links.Sync()
		a.conn.links.Report(control.ServerID(), []protocol.FleetMember{{ServerID: a.ServerID(), Online: true}, {ServerID: control.ServerID(), Online: true}, {ServerID: b.ServerID(), Name: "Beta", Online: true}, {ServerID: "gone", JoinedAt: 1, RemovedAt: 2}})
		hosts, err := a.fleetHosts()
		if err != nil || len(hosts) != 2 {
			t.Fatalf("a lists %+v, %v", hosts, err)
		}
		return hosts[1].ID == b.ServerID() && hosts[1].Name == "Beta" && hosts[1].Status == "online"
	})
	var projects []protocol.Project
	if err := a.cl.RouteCall(ctx, b.ServerID(), protocol.MsgProjectListReq, nil, &projects); err != nil || len(projects) != 1 || projects[0].ID != b.project.ID {
		t.Errorf("a host without an address: %+v, %v", projects, err)
	}
}

// TestARoutedSessionKeepsToTheRightsOfTheDevice tries to get more rights on a host than on the entry.
func TestARoutedSessionKeepsToTheRightsOfTheDevice(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	all := startPlacedHosts(t, ctx, 8, "a", "b")
	a, b := all[0], all[1]
	id := a.link(t, ctx, "Beta", b)
	phone := a.phone(t, ctx, protocol.PresetViewer)

	hello := func(more string) string {
		return `{"clientId":"x","clientType":"desktop","protocolVersion":` + string(must(json.Marshal(protocol.ProtocolVersion))) + more + `,"type":"hello"}`
	}
	info := func(rt *client.RouteTransport) (info protocol.ServerInfoPayload, err error) {
		for {
			_, data, err := rt.Read(ctx)
			if err != nil {
				return info, err
			}
			var env protocol.Envelope
			if json.Unmarshal(data, &env) == nil && env.Type == protocol.EnvelopeStatus {
				return info, json.Unmarshal(env.Payload, &info)
			}
		}
	}
	viewer, _ := protocol.PresetPermissions(protocol.PresetViewer)
	for name, more := range map[string]string{
		"nothing":     "",
		"all rights":  `,"permissions":["daemon.read","daemon.manage","workspace.read","workspace.write"]`,
		"null":        `,"permissions":null`,
		"later hello": "",
	} {
		rt, err := phone.OpenRoute(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.Write(ctx, websocket.MessageText, []byte(hello(more))); err != nil {
			t.Fatal(err)
		}
		if name == "later hello" {
			if _, err := info(rt); err != nil {
				t.Fatal(err)
			}
			if err := rt.Write(ctx, websocket.MessageText, []byte(hello(`,"permissions":["daemon.manage"]`))); err != nil {
				t.Fatal(err)
			}
			if got, err := info(rt); err == nil {
				t.Errorf("a second hello on a routed session must close the route, got %+v", got.Access)
			} else if !strings.Contains(err.Error(), "StatusPolicyViolation") && !strings.Contains(err.Error(), "re-authenticate") {
				t.Errorf("a second hello closed with unexpected error: %v", err)
			}
			_ = rt.Close(websocket.StatusNormalClosure, "")
			continue
		}
		got, err := info(rt)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name != "later hello" && !slices.Equal(got.Access.Permissions, viewer) || len(got.Access.Permissions) > len(viewer) {
			t.Errorf("%s: %v", name, got.Access.Permissions)
		}
		_ = rt.Close(websocket.StatusNormalClosure, "")
	}

	// The host takes this connection for the owner's until the hello, so nothing else may come first.
	session := []byte(`{"type":"session","payload":{"type":"` + protocol.MsgFetchSessionsReq + `","requestId":"1"}}`)
	for name, first := range map[string][]byte{"a request": session, "another case": []byte(hello(`,"Permissions":["daemon.manage"]`)), "two types": []byte(hello(`,"Type":"session"`))} {
		rt, err := phone.OpenRoute(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.Write(ctx, websocket.MessageText, first); err != nil {
			t.Fatal(err)
		}
		if _, data, err := rt.Read(ctx); err == nil {
			t.Errorf("%s as the first message was answered with %s", name, data)
		}
	}
	rt, err := phone.OpenRoute(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Write(ctx, websocket.MessageBinary, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rt.Read(ctx); err == nil {
		t.Error("a binary message was taken first")
	}

	// New rights end the session with the old ones.
	live := dialTestClient(t, ctx, client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(phone, id)}, client.EventHandlers{})
	list, err := a.store.ListPrincipals()
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v, %v", list, err)
	}
	if _, err := a.cl.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{PrincipalID: list[0].ID, Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the session with the old rights to end", func() bool { return !live.Connected() })
	if err := phone.RouteCall(ctx, id, protocol.MsgFetchSessionsReq, nil, nil); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("a request with rights that the device lost: %v", err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Only the control computer signs in to a cloud node. The others keep it on their lists whoever began the last exchange, and open it through the control computer.
func TestEveryComputerOpensACloudNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, _ := newControlledHosts(t, ctx)
	node := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := control.store.SaveConnectedHost(protocol.ConnectedHost{ID: "cloud-1", Name: "Cloud", URL: node.WSURL()}); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()
	waitFor(t, 20*time.Second, "the control computer to reach the node", func() bool {
		return control.conn.links.Overlay([]protocol.ConnectedHost{{ID: "cloud-1"}})[0].Status == "online"
	})
	phone := a.phone(t, ctx, protocol.PresetOperator)
	for name, exchange := range map[string]func(){"control": control.conn.fleet.Exchange, "worker": a.conn.fleet.Exchange} {
		exchange()
		hosts, err := phone.ListHubHosts(ctx)
		if i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == node.ServerID() }); err != nil || i < 0 || hosts[i].Name != "Cloud" || hosts[i].Status != "online" {
			t.Errorf("after an exchange by the %s, a worker lists %+v, %v", name, hosts, err)
		}
		var projects []protocol.Project
		if err := phone.RouteCall(ctx, node.ServerID(), protocol.MsgProjectListReq, nil, &projects); err != nil {
			t.Errorf("after an exchange by the %s: %v", name, err)
		}
		// The tools of a session see and reach the node as well.
		tools := mcpRemoteHosts{d: a.Daemon}
		hosts, err = tools.AllHosts(ctx)
		if i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == node.ServerID() }); err != nil || i < 0 || hosts[i].Status != "online" {
			t.Errorf("after an exchange by the %s, the tools list %+v, %v", name, hosts, err)
		}
		if err := tools.Call(ctx, node.ServerID(), protocol.MsgProjectListReq, nil, &projects); err != nil {
			t.Errorf("after an exchange by the %s, the tools do not reach the node: %v", name, err)
		}
	}
	if !slices.Contains(a.knownHosts(), node.ServerID()) {
		t.Error("work of a worker may not go to the node")
	}
}

// A worker linked one-way to the control computer (as when behind NAT) pulls new and removed cloud nodes as soon as the control computer broadcasts a host change, and pushes the updated fleet to paired devices without waiting for fleetInterval.
func TestNewCloudNodeSyncsToWorkerWithoutReverseLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if err := control.conn.fleet.Promote(); err != nil {
		t.Fatal(err)
	}
	worker := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := worker.store.SaveConnectedHost(protocol.ConnectedHost{ID: "control", Name: "Control", URL: control.WSURL()}); err != nil {
		t.Fatal(err)
	}
	worker.conn.links.Sync()
	waitFor(t, 20*time.Second, "worker to link to control and learn its role", func() bool {
		return worker.conn.fleet.Control() == control.ServerID() && worker.conn.links.Overlay([]protocol.ConnectedHost{{ID: "control"}})[0].Status == "online"
	})
	// Confirm control has no reverse link to worker.
	if list, err := control.listHosts(); err != nil || len(list) != 0 {
		t.Fatalf("expected one-way worker->control link, control has %+v (%v)", list, err)
	}

	inv, err := worker.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	pushed := make(chan []protocol.ConnectedHost, 32)
	phone := dialTestClient(t, ctx, client.Options{URL: worker.WSURL(), ClientType: protocol.ClientDesktop, AuthToken: inv.Offer.AuthToken}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgHubHostsChanged {
				var hosts []protocol.ConnectedHost
				if json.Unmarshal(sm.Data, &hosts) == nil {
					select {
					case pushed <- hosts:
					default:
					}
				}
			}
		},
	})

	azure := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := control.store.SaveConnectedHost(protocol.ConnectedHost{ID: "cloud-azure-1", Name: "Azure node", URL: azure.WSURL()}); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()

	// Without manual Exchange(), worker must pull the new cloud node and list it online.
	waitFor(t, 15*time.Second, "worker to list the new Azure cloud node", func() bool {
		hosts, err := phone.ListHubHosts(ctx)
		if err != nil {
			return false
		}
		i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == azure.ServerID() })
		return i >= 0 && hosts[i].Name == "Azure node" && hosts[i].Status == "online"
	})
	// Phone must also receive a MsgHubHostsChanged push containing the Azure node.
	waitFor(t, 10*time.Second, "phone to receive MsgHubHostsChanged with Azure node", func() bool {
		for {
			select {
			case hosts := <-pushed:
				i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == azure.ServerID() })
				if i >= 0 && hosts[i].Status == "online" {
					return true
				}
			default:
				return false
			}
		}
	})

	// Removing the cloud node on control propagates to worker without manual Exchange().
	if err := control.store.DeleteConnectedHost("cloud-azure-1"); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()
	waitFor(t, 15*time.Second, "worker to drop the removed Azure cloud node", func() bool {
		hosts, err := phone.ListHubHosts(ctx)
		if err != nil {
			return false
		}
		return !slices.ContainsFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == azure.ServerID() })
	})
}

// The control computer loses the way to the entry. Without its control center it leaves that one out, and with it tells what it last knew, which has no archived sessions.
func TestAnEntryListsItsOwnSessions(t *testing.T) {
	t.Run("left out", func(t *testing.T) { testEntryListsItsOwnSessions(t, false) })
	t.Run("as last known", func(t *testing.T) { testEntryListsItsOwnSessions(t, true) })
}

func testEntryListsItsOwnSessions(t *testing.T, center bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, _ := newControlledHosts(t, ctx)
	if center {
		if _, err := control.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ControlCenter.Enabled = true }); err != nil {
			t.Fatal(err)
		}
		control.control.tick(time.Now())
	}
	start := func(h *placedHost) string {
		t.Helper()
		req := h.request("Hello")
		req.Placement = nil
		resp, err := h.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.Session.ID
	}
	there, open, archived := start(control), start(a), start(a)
	if _, err := a.cl.ArchiveSession(ctx, archived, true); err != nil {
		t.Fatal(err)
	}
	// expect waits until a answers with exactly the sessions in want.
	expect := func(when string, req protocol.ControlSessionsRequest, want ...string) {
		t.Helper()
		slices.Sort(want)
		waitFor(t, 20*time.Second, when, func() bool {
			res, err := a.cl.ControlSessions(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, len(res.Sessions))
			for i, s := range res.Sessions {
				if got[i] = s.SessionID; s.HostOffline {
					return false
				}
			}
			slices.Sort(got)
			return slices.Equal(got, want)
		})
	}
	all := protocol.ControlSessionsRequest{Archived: true, Brief: true}
	expect("all sessions while the control computer reaches both", all, there, open, archived)

	// remembered reports whether the control computer lists the open session of a as last known.
	remembered := func() bool {
		res, err := control.cl.ControlSessions(ctx, all)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(res.Sessions, func(r protocol.ControlSessionReport) bool {
			return r.SessionID == open && (r.HostOffline || r.Incomplete != "")
		})
	}

	h, ok := control.conn.links.Resolve(a.ServerID())
	if !ok {
		t.Fatal("the control computer does not know a")
	}
	h.URL = "ws://127.0.0.1:1/ws"
	if _, err := control.store.SaveConnectedHost(h); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()
	waitFor(t, 20*time.Second, "the control computer to lose a", func() bool { _, _, err := control.conn.links.Client(h.ID); return err != nil })
	if center {
		waitFor(t, 20*time.Second, "the control computer to tell what it last knew of a", remembered)
	}
	expect("all sessions with a out of reach", all, there, open, archived)
	expect("the sessions that are not archived", protocol.ControlSessionsRequest{Brief: true}, there, open)
	expect("the ones asked for", protocol.ControlSessionsRequest{Brief: true, SessionIDs: []string{there}}, there)
	if center {
		expect("the ones of a by the name it has at the control computer", protocol.ControlSessionsRequest{Archived: true, Brief: true, Host: h.Name}, open, archived)
	}
}

// A computer without a password tells every connection from itself what happens in its sessions, before a hello too. A device with limited rights, which another computer passes on to it, hears nothing of that until its rights are known there.
func TestARoutedSessionHearsNothingBeforeItsHello(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	all := startPlacedHosts(t, ctx, 8, "a", "b")
	a, b := all[0], all[1]
	id := a.link(t, ctx, "Beta", b)
	phone := a.phone(t, ctx, protocol.PresetViewer)
	before := len(b.clientsSnapshot())
	rt, err := phone.OpenRoute(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "b to have the connection", func() bool { return len(b.clientsSnapshot()) > before })
	b.broadcastSessionUpdate(&protocol.SessionSnapshot{ID: "se-private", Title: "private"})

	hello := `{"clientId":"x","clientType":"desktop","protocolVersion":` + string(must(json.Marshal(protocol.ProtocolVersion))) + `,"type":"hello"}`
	if err := rt.Write(ctx, websocket.MessageText, []byte(hello)); err != nil {
		t.Fatal(err)
	}
	var env protocol.Envelope
	if _, data, err := rt.Read(ctx); err != nil || json.Unmarshal(data, &env) != nil || env.Type != protocol.EnvelopeStatus {
		t.Fatalf("the first message is %s, %v, and not the answer to the hello", data, err)
	}
	b.broadcastSessionUpdate(&protocol.SessionSnapshot{ID: "se-later", Title: "later"})
	for {
		_, data, err := rt.Read(ctx)
		if err != nil {
			t.Fatalf("nothing of the sessions after the hello: %v", err)
		}
		if strings.Contains(string(data), "se-private") {
			t.Fatalf("heard %s", data)
		}
		if strings.Contains(string(data), "se-later") {
			return
		}
	}
}
