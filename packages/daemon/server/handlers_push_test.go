//go:build !js

package server

import (
	"context"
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
	// A device that knows its own token removes itself as before.
	if err := phone.UnregisterPushDevice(ctx, "ExponentPushToken[owner]"); err != nil {
		t.Fatal(err)
	}
	if left := list(owner); len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
}
