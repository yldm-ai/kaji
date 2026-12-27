//go:build !js && !ios && !android

package state

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func roadNames(s *AppState, h HostEntry, noLAN bool) string {
	var out []string
	for _, w := range s.waysTo(h, noLAN) {
		out = append(out, strings.TrimSuffix(w.Name, protocol.SealedPath))
	}
	return strings.Join(out, " ")
}

func TestWaysToAPairedComputer(t *testing.T) {
	key := relay.EncodeKeyBase64([relay.KeyLength]byte{1})
	const addrs = "192.168.1.5:6767 100.64.0.7:6767 https://kaji.example.com"
	s := &AppState{}

	lan := HostEntry{ID: "lan", URL: "ws://192.168.1.5:6767/ws", PubKey: key}
	lan.useAddresses(protocol.PairingOffer{DirectURL: lan.URL, Addresses: addrs})
	if lan.URL != "ws://192.168.1.5:6767/relay/ws" || lan.Address() != "192.168.1.5:6767, 100.64.0.7:6767, kaji.example.com" {
		t.Fatalf("paired as %+v, shown as %q", lan, lan.Address())
	}
	if got := roadNames(s, lan, false); got != "ws://192.168.1.5:6767 ws://100.64.0.7:6767 wss://kaji.example.com" {
		t.Errorf("ways %q", got)
	}
	if got := roadNames(s, lan, true); got != "ws://100.64.0.7:6767 wss://kaji.example.com" {
		t.Errorf("without the local network %q", got)
	}

	tail := HostEntry{ID: "tail", URL: "ws://100.64.0.9:6767/relay/ws", Transport: protocol.SessionTransportTailscale, PubKey: key}
	tail.useAddresses(protocol.PairingOffer{TailnetURL: tail.URL, Addresses: addrs})
	if got := roadNames(s, tail, false); got != "ws://192.168.1.5:6767 ws://100.64.0.9:6767 ws://100.64.0.7:6767 wss://kaji.example.com" {
		t.Errorf("ways over Tailscale %q", got)
	}

	// A pairing of an older daemon goes on as it was until that computer says where it is.
	old := HostEntry{ID: "old", URL: "ws://192.168.1.6:6767/ws", PubKey: key}
	old.useAddresses(protocol.PairingOffer{DirectURL: old.URL})
	if old.URL != "ws://192.168.1.6:6767/ws" || s.hostDialer(old, false) != nil {
		t.Errorf("an old pairing became %+v", old)
	}
	// Without the key, or through a tunnel, nothing says who answers at another address.
	for _, h := range []HostEntry{{ID: "a", URL: "ws://192.168.1.5:6767/ws"}, {ID: "b", URL: "anytls://example.com", Transport: HostTransportAnyTLS, PubKey: key}, {ID: "c", URL: "ws://192.168.1.5:6767/ws", PubKey: "no key"}} {
		before := h
		h.useAddresses(protocol.PairingOffer{Addresses: addrs})
		if h != before || s.hostDialer(h, false) != nil {
			t.Errorf("%s became %+v", h.ID, h)
		}
	}
}

// A phone whose first address leads nowhere connects over the next one, and keeps the addresses that the computer has later.
func TestPairingOverTheSecondAddress(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startPairingPhone(t)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	offer, err := relay.DecodePairingURL(inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	offer.DirectURL, offer.Addresses = "ws://127.0.0.1:1/ws", "127.0.0.1:1 "+d.Addr()
	link, err := relay.EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		if err := phone.AddHostFromPairing(link, "Desk"); err != nil {
			t.Error(err)
		}
	})
	app.WaitUntil(10*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	h := phone.Hosts.GetUntracked()[0]
	if h.Token == "" || h.Token == offer.AuthToken || !strings.Contains(h.Addresses, d.Addr()) {
		t.Fatalf("paired as %+v", h)
	}
	phone.noteAddresses(h, "10.0.0.8:6767 "+d.Addr())
	app.WaitUntil(5*time.Second, func() bool {
		return strings.HasPrefix(phone.Hosts.GetUntracked()[0].Addresses, "ws://10.0.0.8:6767") && strings.Contains(phone.RemoteHostsPref.GetUntracked(), "10.0.0.8")
	})
	if now := phone.Hosts.GetUntracked()[0]; now.credentialAccount() != h.credentialAccount() {
		t.Error("another address loses the credential")
	}
}
