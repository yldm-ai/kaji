//go:build !js

package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A daemon on the loopback interface opens its Tailscale address only with the setting, and takes nothing but encrypted connections with a credential there.
func TestDevicesEnterOverTheTailscaleOfTheComputer(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Fleet: &FleetOptions{
		SelfAddresses: func(protocol.ConnectedHost) []string { return nil },
		ShareAddress:  func(protocol.ConnectedHost) string { return "" },
		EntryListen:   func() []string { return []string{"127.0.0.1:0"} },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	set := func(on bool) {
		t.Helper()
		if _, err := d.cfgMgr.SetConfigValue("tailnet_entry", on); err != nil {
			t.Fatal(err)
		}
		d.tailnetEntry.sync()
	}
	if got := d.addresses(); got != "" {
		t.Fatalf("open at %q without the setting", got)
	}
	set(true)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	entry := inv.Offer.Addresses
	if entry == "" || entry == d.Addr() {
		t.Fatalf("the code names %q", entry)
	}
	for _, path := range []string{"/", "/ws", "/health", "/status", "/mcp/sessions"} {
		resp, err := http.Get("http://" + entry + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s answers %d", path, resp.StatusCode)
		}
	}
	road := client.SealedRoad(protocol.SealedURLs(entry)[0], inv.Offer.DaemonPublicKey)
	opts := client.Options{URL: road.Name, Dialer: road.Dial}
	stranger := client.New(opts, client.EventHandlers{})
	defer stranger.Close()
	if stranger.Connect(t.Context()) == nil {
		t.Fatal("a peer without a credential is let in")
	}
	opts.AuthToken = inv.Offer.AuthToken
	phone := dialTestClient(t, t.Context(), opts, client.EventHandlers{})
	if info := phone.ServerInfo(); info.IssuedCredential == "" || info.Addresses != entry {
		t.Fatalf("paired with the addresses %q", info.Addresses)
	}
	if addresses, _, ok := d.selfEntry(t.Context()); !ok || addresses != entry {
		t.Errorf("the fleet hears of %q", addresses)
	}
	set(false)
	if got := d.addresses(); got != "" {
		t.Errorf("still open at %q", got)
	}
	if c, err := net.DialTimeout("tcp", entry, time.Second); err == nil {
		c.Close()
		t.Error("the port still answers")
	}
}

func TestEntryTakesTailscalePeersOnly(t *testing.T) {
	d := &Daemon{}
	h := (&tailnetEntry{d: d, sealed: d.handleNoiseWS}).handler()
	for remote, want := range map[string]int{"192.168.1.9:5000": http.StatusForbidden, "127.0.0.1:5000": http.StatusForbidden, "100.64.0.9:5000": http.StatusUpgradeRequired} {
		req := httptest.NewRequest(http.MethodGet, protocol.SealedPath, nil)
		req.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("%s gets %d, want %d", remote, w.Code, want)
		}
	}
}

func TestTailscaleAddrsOf(t *testing.T) {
	nets := func(cidrs ...string) (out []net.Addr) {
		for _, c := range cidrs {
			ip, n, err := net.ParseCIDR(c)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, &net.IPNet{IP: ip, Mask: n.Mask})
		}
		return out
	}
	for _, c := range []struct {
		name  string
		addrs []net.Addr
		want  []string
	}{
		{"tailscale0", nets("100.64.0.7/32"), []string{"100.64.0.7"}},
		{"utun4", nets("100.64.0.7/32", "fd7a:115c:a1e0::7/48"), []string{"100.64.0.7"}},
		{"ppp0", nets("100.70.1.2/32", "2001:db8::1/64"), nil}, // the network of a provider
		{"en0", nets("192.168.1.5/24"), nil},
	} {
		var got []string
		for _, ip := range tailscaleAddrsOf(c.name, c.addrs) {
			got = append(got, ip.String())
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %s, want %s", c.name, strings.Join(got, " "), strings.Join(c.want, " "))
		}
	}
}
