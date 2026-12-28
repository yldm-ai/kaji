//go:build !js

package tailnet

import (
	"net/netip"
	"slices"
	"testing"
)

// A phone that leaves the Wi-Fi tells Tailscale the new interface once, and keeps the last one while it has none.
func TestRouteWatchTellsOfANewInterface(t *testing.T) {
	now, injected := "en0", 0
	var told []string
	w := &routeWatch{find: func() string { return now }, tell: func(name string) { told = append(told, name) }}
	w.check() // Before the node starts, when there is nobody to wake.
	w.inject = func() { injected++ }
	for _, now = range []string{"en0", "", "pdp_ip0", "pdp_ip0", "en0"} {
		w.check()
	}
	if want := []string{"en0", "pdp_ip0", "en0"}; !slices.Equal(told, want) || injected != 2 {
		t.Errorf("told %q, want %q; woke Tailscale %d times, want 2", told, want, injected)
	}
	(*routeWatch)(nil).check()
	(*routeWatch)(nil).follow(nil)
}

func TestInterfaceWith(t *testing.T) {
	if interfaceWith(netip.MustParseAddr("127.0.0.1")) == "" {
		t.Error("no interface has the loopback address")
	}
	if got := interfaceWith(netip.MustParseAddr("192.0.2.77")); got != "" {
		t.Errorf("%s has an address of nobody", got)
	}
}
