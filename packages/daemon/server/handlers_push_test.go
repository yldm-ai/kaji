//go:build !js

package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPushTokensAreForManagers lets a phone that may not manage the daemon add a webhook, find it in the list again and remove it without seeing the token and address of any device.
func TestPushTokensAreForManagers(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	phone, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.RegisterPushDevice(ctx, protocol.PushDevice{Token: "ExponentPushToken[owner]", Platform: "ios", DeviceName: "Owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := phone.RegisterPushDevice(ctx, protocol.PushDevice{Token: "webhook-1", Platform: "webhook", DeviceName: "Pager", EndpointURL: "https://user:pw@ntfy.example/topic-1?auth=k-1"}); err != nil {
		t.Fatal(err)
	}
	list := func(c *client.Client) map[string]protocol.PushDevice {
		t.Helper()
		devices, err := c.ListPushDevices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]protocol.PushDevice{}
		for _, dev := range devices {
			byName[dev.DeviceName] = dev
		}
		return byName
	}

	seen := list(phone)
	if len(seen) != 2 || seen["Owner"].Token == seen["Pager"].Token {
		t.Fatalf("the phone cannot tell the devices apart: %+v", seen)
	}
	for _, dev := range seen {
		if dev.Token == "" || strings.Contains(dev.Token, "owner") || strings.Contains(dev.Token, "webhook-1") {
			t.Errorf("the phone sees the token %q of %s", dev.Token, dev.DeviceName)
		}
	}
	if got := seen["Pager"].EndpointURL; got != "https://ntfy.example" {
		t.Errorf("the phone sees the address %q", got)
	}
	if again := list(phone); again["Pager"].Token != seen["Pager"].Token {
		t.Error("the same device has another name in the next list")
	}
	// Whoever manages the daemon gets the list whole, also after the phone asked for it.
	if full := list(owner); full["Owner"].Token != "ExponentPushToken[owner]" || full["Pager"].Token != "webhook-1" || !strings.HasSuffix(full["Pager"].EndpointURL, "topic-1?auth=k-1") {
		t.Errorf("the owner sees %+v", full)
	}

	if err := phone.UnregisterPushDevice(ctx, seen["Pager"].Token); err != nil {
		t.Fatal(err)
	}
	if left := list(owner); len(left) != 1 || left["Owner"].Token == "" {
		t.Fatalf("after the phone removed its webhook: %+v", left)
	}
	// A name out of an earlier list says that nothing was removed.
	if err := phone.UnregisterPushDevice(ctx, seen["Pager"].Token); err == nil {
		t.Error("removing a device that is gone by the name of the list succeeds")
	}
	// A device that knows its own token removes itself, also after it was paired anew.
	if err := phone.UnregisterPushDevice(ctx, "ExponentPushToken[owner]"); err != nil {
		t.Fatal(err)
	}
	if left := list(owner); len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
}

// TestPushDevicesOfOthersNeedDaemonManage lets devices that only read remove what they registered themselves, and nothing else of the list.
func TestPushDevicesOfOthersNeedDaemonManage(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	device := func(limit []protocol.DaemonPermission) *client.Client {
		t.Helper()
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
		if err != nil {
			t.Fatal(err)
		}
		return dialTestClient(t, ctx, client.Options{URL: d.WSURL(), AuthToken: inv.Offer.AuthToken, Permissions: limit}, client.EventHandlers{})
	}
	named := func(c *client.Client, name string) protocol.PushDevice {
		t.Helper()
		devices, err := c.ListPushDevices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(devices, func(dev protocol.PushDevice) bool { return dev.DeviceName == name })
		if i < 0 {
			t.Fatalf("no %s in %+v", name, devices)
		}
		return devices[i]
	}
	register := func(c *client.Client, name string) {
		t.Helper()
		if _, err := c.RegisterPushDevice(ctx, protocol.PushDevice{Token: "webhook-of-" + name, DeviceName: name, EndpointURL: "https://ntfy.example/" + name, RegisteredBy: "pr-forged"}); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(c *client.Client, name string) {
		t.Helper()
		err := c.UnregisterPushDevice(ctx, named(c, name).Token)
		if err == nil || !strings.Contains(err.Error(), "permission denied") || !strings.Contains(err.Error(), string(protocol.PermDaemonManage)) {
			t.Fatalf("removing %s: %v", name, err)
		}
		named(owner, name)
	}

	mine, other := device(nil), device(nil)
	register(mine, "mine")
	register(other, "other")
	register(owner, "owner")
	refused(mine, "other")
	refused(mine, "owner")
	if by := named(mine, "other").RegisteredBy; by != "" {
		t.Errorf("a reader sees that %s registered the device of another", by)
	}
	if by, want := named(owner, "mine").RegisteredBy, mine.ServerInfo().Access.PrincipalID; by != want {
		t.Errorf("registered by %q, want %q", by, want)
	}

	// Another computer passes the sessions of several devices on under one name.
	passedOn := device([]protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead})
	register(passedOn, "behind")
	refused(passedOn, "behind")

	if err := mine.UnregisterPushDevice(ctx, named(mine, "mine").Token); err != nil {
		t.Errorf("a device cannot remove itself: %v", err)
	}
	for _, name := range []string{"other", "behind", "owner"} {
		if err := owner.UnregisterPushDevice(ctx, named(owner, name).Token); err != nil {
			t.Errorf("who manages the daemon cannot remove %s: %v", name, err)
		}
	}
	if left, err := owner.ListPushDevices(ctx); err != nil || len(left) != 0 {
		t.Errorf("left: %+v, %v", left, err)
	}
}
