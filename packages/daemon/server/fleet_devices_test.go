//go:build !js

package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAPairedDeviceEntersByEveryComputer pairs a phone with one worker of a fleet and uses its credential on the others.
func TestAPairedDeviceEntersByEveryComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	inv, err := a.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator, Label: "Phone"})
	if err != nil {
		t.Fatal(err)
	}
	phone := dialTestClient(t, ctx, client.Options{URL: a.WSURL(), ClientType: protocol.ClientDesktop, AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
	credential, id := phone.ServerInfo().IssuedCredential, phone.ServerInfo().Access.PrincipalID
	enter := func(h *placedHost) (*client.Client, error) {
		cl := client.New(client.Options{URL: h.WSURL(), ClientType: protocol.ClientDesktop, AuthToken: credential}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl, nil
	}
	var there *client.Client
	for name, h := range map[string]*placedHost{"control": control, "b": b} {
		waitFor(t, 20*time.Second, name+" to know the phone", func() bool { cl, err := enter(h); there = cl; return err == nil })
		if access := there.ServerInfo().Access; access.PrincipalID != id || protocol.PresetFor(access.Permissions) != protocol.PresetOperator {
			t.Fatalf("on %s the phone is %+v", name, access)
		}
	}
	waitFor(t, 20*time.Second, "a to name the other entries", func() bool {
		hosts, err := phone.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string]string{}
		for _, h := range hosts {
			if h.EntryKey != "" {
				entries[h.ServerID] = h.EntryAddresses
			}
		}
		return len(entries) == 2 && strings.Contains(control.WSURL(), "//"+entries[control.ServerID()]+"/") && strings.Contains(b.WSURL(), "//"+entries[b.ServerID()]+"/")
	})

	// Rights that change on one computer change on all, also of sessions that are open.
	onB, err := enter(b)
	if err != nil {
		t.Fatal(err)
	}
	viewer, _ := protocol.PresetPermissions(protocol.PresetViewer)
	if _, err := control.cl.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{PrincipalID: id, Permissions: viewer}); err != nil {
		t.Fatal(err)
	}
	denied := func(cl *client.Client) bool {
		return cl.Call(ctx, protocol.MsgAbortSessionReq, map[string]string{"sessionId": "none"}, nil) != nil && !newSessionPermissions(principalOf(t, b, id).Permissions).has(protocol.PermWorkspaceWrite)
	}
	waitFor(t, 20*time.Second, "b to take the rights away", func() bool { return denied(onB) })
	waitFor(t, 20*time.Second, "its open sessions to lose them", func() bool {
		return !slices.ContainsFunc(b.sessionsForPrincipal(id), func(c *wsClient) bool { return c.permissions().has(protocol.PermWorkspaceWrite) })
	})

	// A revoked one is out everywhere, and an older word about it does not bring it back.
	devices, err := a.store.FleetDevices()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.cl.RevokePrincipal(ctx, id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "a to turn the phone out", func() bool { return !phone.Connected() })
	for i := range devices {
		devices[i].ChangedAt += int64(time.Hour / time.Millisecond)
	}
	if err := a.takeFleetDevices(devices); err != nil {
		t.Fatal(err)
	}
	if _, err := enter(a); err == nil {
		t.Error("a lets a revoked phone in")
	}
}

func principalOf(t *testing.T, h *placedHost, id string) protocol.AccessPrincipal {
	t.Helper()
	p, ok, err := h.store.GetPrincipal(id)
	if err != nil || !ok {
		t.Fatal(id, ok, err)
	}
	return p
}

// TestOnlyAnOwnerBringsDevices has a daemon that may exchange the fleet but is not the owner here.
func TestOnlyAnOwnerBringsDevices(t *testing.T) {
	d := startFleet(t, 2)
	dev := protocol.FleetDevice{ID: "pr-intruder", TokenHash: store.HashSecret(deviceTokenPrefix + "x"), Name: "Intruder", Permissions: protocol.AllDaemonPermissions, CreatedAt: time.Now()}
	in := protocol.FleetSync{ServerID: d[1].ServerID(), Members: []protocol.FleetMember{{ServerID: d[1].ServerID(), JoinedAt: 1}}, Devices: []protocol.FleetDevice{dev}}
	inv, err := d[0].CreateInvitation(protocol.CreateInvitationRequest{Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermTunnelManage}})
	if err != nil {
		t.Fatal(err)
	}
	guest := dialTestClient(t, t.Context(), client.Options{URL: d[0].WSURL(), AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
	var out protocol.FleetSync
	if err := guest.Call(t.Context(), protocol.MsgHubFleetSyncReq, in, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Devices) != 0 {
		t.Errorf("the answer names the devices %+v", out.Devices)
	}
	if _, err := d[0].admit(deviceTokenPrefix+"x", protocol.ClientDesktop, "", false); !errors.Is(err, errUnknownDevice) {
		t.Fatalf("the device of a guest is let in: %v", err)
	}
	if err := d[0].cl.Call(t.Context(), protocol.MsgHubFleetSyncReq, in, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := d[0].admit(deviceTokenPrefix+"x", protocol.ClientDesktop, "", false); err != nil {
		t.Fatalf("the device of the owner is not let in: %v", err)
	}

	// A computer that is removed from the fleet keeps only the devices that were paired with it.
	in.Members = append(in.Members, protocol.FleetMember{ServerID: d[0].ServerID(), JoinedAt: 1, RemovedAt: time.Now().Add(time.Hour).UnixMilli()})
	if err := d[0].cl.Call(t.Context(), protocol.MsgHubFleetSyncReq, in, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := d[0].admit(deviceTokenPrefix+"x", protocol.ClientDesktop, "", false); !errors.Is(err, errUnknownDevice) {
		t.Fatalf("a computer that left lets the devices of the fleet in: %v", err)
	}
	if _, ok, err := d[0].store.GetPrincipal(guest.ServerInfo().Access.PrincipalID); err != nil || !ok {
		t.Fatalf("its own device is gone: %v", err)
	}
}
