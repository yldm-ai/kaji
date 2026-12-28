//go:build !js && !ios

package tailnet

// newRouteWatch is nil where Tailscale finds the interface by itself.
func newRouteWatch() *routeWatch { return nil }
