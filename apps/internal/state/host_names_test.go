package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadableHostName(t *testing.T) {
	for _, c := range []struct{ name, address, want string }{
		{"Study", "ws://192.168.1.5:6767/ws", "Study"},
		{"842f574b78da", "ws://192.168.1.5:6767/ws", "192.168.1.5"},
		{"", "ws://100.64.0.7:6767/relay/ws", "100.64.0.7"},
		{"842f574b78da", "", "842f574b78da"},
		{"cafe-mac-mini", "ws://192.168.1.5:6767/ws", "cafe-mac-mini"},
	} {
		if got := ReadableHostName(c.name, c.address); got != c.want {
			t.Errorf("ReadableHostName(%q, %q) = %q, want %q", c.name, c.address, got, c.want)
		}
	}
}

func TestServerName(t *testing.T) {
	for _, c := range []struct{ fleet, system, want string }{
		{"mac-studio", "Mac", "mac-studio"},
		{"macbook-air", "842f574b78da", "macbook-air"},
		{"", "blackmac.local", "blackmac.local"},
		{"100.64.0.7", "blackmac", "blackmac"},
		{"", "842f574b78da", ""},
	} {
		if got := ServerName(protocol.ServerInfoPayload{Name: c.fleet, Hostname: c.system}); got != c.want {
			t.Errorf("ServerName(%q, %q) = %q, want %q", c.fleet, c.system, got, c.want)
		}
	}
}

// A name that somebody typed stays; what the pairing took from the computer gives way to the name in the fleet.
func TestGivenName(t *testing.T) {
	info := protocol.ServerInfoPayload{Name: "mac-studio", Hostname: "Mac"}
	for name, want := range map[string]bool{"Study": true, "mac-studio": true, "": false, "100.64.0.7": false, "842f574b78da": false, "Mac": false, "mac": false} {
		if got := givenName(name, info); got != want {
			t.Errorf("givenName(%q) = %v, want %v", name, got, want)
		}
	}
}
