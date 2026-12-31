//go:build !js

package daemoncmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOfferReachable(t *testing.T) {
	for _, c := range []struct {
		offer protocol.PairingOffer
		want  bool
	}{
		{protocol.PairingOffer{}, false},
		{protocol.PairingOffer{DirectURL: "ws://127.0.0.1:6767/ws"}, false},
		{protocol.PairingOffer{DirectURL: "ws://[::1]:6767/ws"}, false},
		{protocol.PairingOffer{DirectURL: "ws://localhost:6767/ws"}, false},
		{protocol.PairingOffer{DirectURL: "ws://0.0.0.0:6767/ws"}, false},
		{protocol.PairingOffer{DirectURL: "ws://127.0.0.1:6767/ws", Addresses: "127.0.0.1:7000"}, false},
		{protocol.PairingOffer{DirectURL: "ws://192.168.1.10:6767/ws"}, true},
		{protocol.PairingOffer{TailnetURL: "ws://100.64.0.2:6767/relay/ws"}, true},
		{protocol.PairingOffer{DirectURL: "ws://127.0.0.1:6767/ws", Addresses: "https://kaji.example.com"}, true},
		{protocol.PairingOffer{DirectURL: "anytls://secret@home.example.com:8443/?daemon=192.168.1.10%3A6767"}, true},
	} {
		if got := offerReachable(c.offer); got != c.want {
			t.Errorf("offerReachable(%+v) = %v, want %v", c.offer, got, c.want)
		}
	}
}

func TestEntryComputers(t *testing.T) {
	host := func(name, status, addresses, key string) protocol.ConnectedHost {
		return protocol.ConnectedHost{ID: "h-" + name, ServerID: name, Name: name, Status: status, EntryAddresses: addresses, EntryKey: key}
	}
	disabled := host("disabled", "online", "192.168.1.3:6767", "k")
	disabled.Disabled = true
	var got []string
	for _, h := range entryComputers([]protocol.ConnectedHost{
		host("offline", "offline", "192.168.1.2:6767", "k"),
		disabled,
		host("no-entry", "online", "", ""),
		host("no-key", "online", "192.168.1.5:6767", ""),
		host("loopback", "online", "127.0.0.1:6767", "k"),
		host("lan", "online", "192.168.1.10:6767", "k"),
		host("tailscale", "online", "192.168.1.11:6767 100.64.0.2:6767", "k"),
	}) {
		got = append(got, h.ServerID)
	}
	if want := []string{"tailscale", "lan"}; !slices.Equal(got, want) {
		t.Errorf("entry computers = %v, want %v", got, want)
	}
}

func TestLinkAllowsNamesSingleRights(t *testing.T) {
	if got := linkAllows([]protocol.DaemonPermission{protocol.PermWorkspaceRead}); !strings.Contains(got, string(protocol.PermWorkspaceRead)) {
		t.Errorf("linkAllows = %q", got)
	}
}
