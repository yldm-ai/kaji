package tailnet

import "tailscale.com/net/netmon"

func newRouteWatch() *routeWatch {
	return &routeWatch{find: routeInterface, tell: netmon.UpdateLastKnownDefaultRouteInterface}
}
