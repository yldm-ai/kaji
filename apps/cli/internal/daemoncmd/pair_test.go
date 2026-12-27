//go:build !js

package daemoncmd

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOfferReachable(t *testing.T) {
	cases := []struct {
		name  string
		offer protocol.PairingOffer
		want  bool
	}{
		{
			name:  "loopback ipv4 only",
			offer: protocol.PairingOffer{DirectURL: "ws://127.0.0.1:6767/ws"},
			want:  false,
		},
		{
			name:  "loopback ipv6 only",
			offer: protocol.PairingOffer{DirectURL: "ws://[::1]:6767/ws"},
			want:  false,
		},
		{
			name:  "localhost only",
			offer: protocol.PairingOffer{DirectURL: "ws://localhost:6767/ws"},
			want:  false,
		},
		{
			name:  "unspecified wildcard only",
			offer: protocol.PairingOffer{DirectURL: "ws://0.0.0.0:6767/ws"},
			want:  false,
		},
		{
			name:  "lan direct url",
			offer: protocol.PairingOffer{DirectURL: "ws://192.168.1.10:6767/ws"},
			want:  true,
		},
		{
			name:  "tailscale url",
			offer: protocol.PairingOffer{TailnetURL: "ws://100.64.0.2:6767/relay/ws"},
			want:  true,
		},
		{
			name:  "loopback direct with configured proxy address",
			offer: protocol.PairingOffer{DirectURL: "ws://127.0.0.1:6767/ws", Addresses: "https://kaji.example.com"},
			want:  true,
		},
		{
			name:  "loopback direct with loopback address",
			offer: protocol.PairingOffer{DirectURL: "ws://127.0.0.1:6767/ws", Addresses: "127.0.0.1:6767"},
			want:  false,
		},
		{
			name:  "anytls direct url",
			offer: protocol.PairingOffer{DirectURL: "anytls://secret@home.example.com:8443/?daemon=192.168.1.10%3A6767"},
			want:  true,
		},
	}
	for _, tc := range cases {
		if got := OfferReachable(tc.offer); got != tc.want {
			t.Errorf("%s: OfferReachable(%+v) = %v, want %v", tc.name, tc.offer, got, tc.want)
		}
	}
}

func TestRankFleetEntryCandidates(t *testing.T) {
	hosts := []protocol.ConnectedHost{
		{ID: "h-off", ServerID: "srv-off", Name: "offline", Status: "offline", EntryAddresses: "192.168.1.2:6767", EntryKey: "k"},
		{ID: "h-dis", ServerID: "srv-dis", Name: "disabled", Status: "online", Disabled: true, EntryAddresses: "192.168.1.3:6767", EntryKey: "k"},
		{ID: "h-self", ServerID: "srv-self", Name: "self", Status: "online", EntryAddresses: "192.168.1.4:6767", EntryKey: "k"},
		{ID: "h-plain", ServerID: "srv-plain", Name: "plain", Status: "online"},
		{ID: "h-lan", ServerID: "srv-lan", Name: "lan", Status: "online", EntryAddresses: "192.168.1.10:6767", EntryKey: "k"},
		{ID: "h-ts", ServerID: "srv-ts", Name: "tail", Status: "online", EntryAddresses: "100.64.0.2:6767", EntryKey: "k"},
		{ID: "h-ctrl", ServerID: "srv-ctrl", Name: "control", Status: "online", EntryAddresses: "192.168.1.20:6767", EntryKey: "k"},
	}
	ranked := rankFleetEntryCandidates(hosts, "srv-self", "srv-ctrl")
	got := make([]string, len(ranked))
	for i, h := range ranked {
		got[i] = h.ServerID
	}
	want := []string{"srv-ctrl", "srv-ts", "srv-lan", "srv-plain"}
	if !slices.Equal(got, want) {
		t.Fatalf("ranked = %v, want %v", got, want)
	}
}

func TestDialLocalAddr(t *testing.T) {
	for in, want := range map[string]string{
		"0.0.0.0:6767":      "127.0.0.1:6767",
		"[::]:6767":         "[::1]:6767",
		":6767":             "127.0.0.1:6767",
		"127.0.0.1:6767":    "127.0.0.1:6767",
		"192.168.1.10:6767": "192.168.1.10:6767",
	} {
		if got := dialLocalAddr(in); got != want {
			t.Errorf("dialLocalAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCollectFleetHostNamesDeduplicatesByServerID(t *testing.T) {
	hosts := []protocol.ConnectedHost{
		{ID: "h-ctrl", ServerID: "srv-ctrl", Name: "devbox"},
		{ID: "h-b", ServerID: "srv-b", Name: "worker-b"},
		{ID: "h-dis", ServerID: "srv-dis", Name: "disabled", Disabled: true},
	}
	got := collectFleetHostNames("srv-a", "devbox", "srv-ctrl", "devbox", hosts, false)
	want := []string{"devbox", "devbox", "worker-b"}
	if !slices.Equal(got, want) {
		t.Fatalf("delegated hosts = %v, want %v", got, want)
	}
	private := collectFleetHostNames("srv-a", "devbox", "srv-a", "devbox", hosts, true)
	if !slices.Equal(private, []string{"devbox"}) {
		t.Fatalf("private hosts = %v, want [devbox]", private)
	}
}
