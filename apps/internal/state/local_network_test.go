package state

import (
	"net/netip"
	"strings"
	"testing"
)

func TestLanHostIsTheAddressLocalNetworkAccessGuards(t *testing.T) {
	for raw, want := range map[string]string{
		"ws://192.168.88.168:6767/ws": "192.168.88.168",
		"ws://10.0.0.5:6767/ws":       "10.0.0.5",
		"ws://[fe80::1]:6767/ws":      "fe80::1",
		"ws://studio.local:6767/ws":   "studio.local",
		"ws://127.0.0.1:6767/ws":      "",
		"ws://[::1]:6767/ws":          "",
		"ws://100.101.102.103/ws":     "",
		"wss://relay.example.com/ws":  "",
		"%":                           "",
	} {
		if got := lanHost(raw); got != want {
			t.Errorf("lanHost(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestLanHostAgreesWithParseAddr(t *testing.T) {
	// looksLikeIP / lanHost parity vs netip.ParseAddr across IPv4, IPv6, .local, and domain names.
	hosts := []string{
		"ws://192.168.1.20:6767/ws",
		"ws://10.0.0.5:6767/ws",
		"ws://127.0.0.1:6767/ws",
		"ws://8.8.8.8:6767/ws",
		"ws://[fe80::1]:6767/ws",
		"ws://[fd00::42]:6767/ws",
		"ws://[::1]:6767/ws",
		"ws://mac-mini.local:6767/ws",
		"wss://box.example.com:8443/ws",
		"ws://123box.example.com:6767/ws",
		"ws://999.999.999.999:6767/ws",
	}
	for _, raw := range hosts {
		got := lanHost(raw)
		_, h, ok := URLHost(raw)
		want := ""
		if ok && h != "" {
			if len(h) >= 6 && strings.EqualFold(h[len(h)-6:], ".local") {
				want = h
			} else if ip, err := netip.ParseAddr(h); err == nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
				want = h
			}
		}
		if got != want {
			t.Errorf("lanHost(%q) = %q, want %q", raw, got, want)
		}
	}
}
