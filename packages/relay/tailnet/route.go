//go:build !js

package tailnet

import (
	"net"
	"net/netip"
	"sync"

	"tailscale.com/net/netmon"
)

// routeWatch tells Tailscale by which interface this device reaches the internet. Tailscale binds its sockets to that interface and opens them again when it changes. On iOS it cannot find out by itself: it looks for a default route with a gateway, which a point-to-point interface such as cellular need not have, and a VPN can go on naming the Wi-Fi it was started on.
//
// Note: why the app has to do this is in .agents/notes/implemented/bug-fix/2026-12-28-tailscale-works-off-wifi.md.
type routeWatch struct {
	find func() string
	tell func(string)

	mu     sync.Mutex
	last   string
	inject func()
}

// check looks at the route again. It is cheap enough for every connection.
func (w *routeWatch) check() {
	if w == nil {
		return
	}
	name := w.find()
	w.mu.Lock()
	defer w.mu.Unlock()
	if name == "" || name == w.last {
		return
	}
	w.last = name
	w.tell(name)
	if w.inject != nil {
		w.inject()
	}
}

// follow checks the route whenever mon sees the network change.
func (w *routeWatch) follow(mon *netmon.Monitor) {
	if w == nil || mon == nil {
		return
	}
	w.mu.Lock()
	w.inject = mon.InjectEvent
	w.mu.Unlock()
	mon.RegisterChangeCallback(func(*netmon.ChangeDelta) { w.check() })
	w.check()
}

// routeInterface names the interface by which this device reaches the internet, or "" without one. Connecting a UDP socket sends nothing; the system only picks the route.
func routeInterface() string {
	for _, to := range []string{"1.1.1.1:53", "[2606:4700:4700::1111]:53"} {
		c, err := net.Dial("udp", to)
		if err != nil {
			continue
		}
		from := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
		_ = c.Close()
		if name := interfaceWith(from); name != "" {
			return name
		}
	}
	return ""
}

func interfaceWith(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	ifaces, _ := net.Interfaces()
	for _, i := range ifaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok {
				if addr, ok := netip.AddrFromSlice(ipNet.IP); ok && addr.Unmap() == ip {
					return i.Name
				}
				continue
			}
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Unmap() == ip {
				return i.Name
			}
		}
	}
	return ""
}
