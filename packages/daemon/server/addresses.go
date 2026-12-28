//go:build !js

package server

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// addresses are where other devices reach this daemon with its key, separated by spaces: the addresses it listens on, those of the local network first and then those of Tailscale, that of its entry on Tailscale (tailnet_entry.go), and the ones the user entered. The entered ones count also when it listens on this computer only, as a proxy may stand before it.
func (d *Daemon) addresses() string {
	var out []string
	if host, port, err := net.SplitHostPort(d.listenAddr); err == nil {
		ip, err := netip.ParseAddr(host)
		switch {
		case isWildcardAddr(d.listenAddr):
			ips := deviceAddrs(host == "0.0.0.0")
			nearness := []string{protocol.PageNetworkLAN, protocol.PageNetworkTailscale, protocol.PageNetworkPublic}
			slices.SortStableFunc(ips, func(a, b netip.Addr) int {
				return slices.Index(nearness, networkOf(a)) - slices.Index(nearness, networkOf(b))
			})
			// A computer with many networks still has room for what the user entered.
			for _, ip := range ips[:min(len(ips), protocol.MaxAddresses-protocol.MaxEnteredAddresses)] {
				out = append(out, net.JoinHostPort(ip.String(), port))
			}
		case err == nil && !ip.Unmap().IsLoopback():
			out = append(out, d.listenAddr)
		}
	}
	out = append(out, d.tailnetEntry.addresses()...)
	for _, a := range d.cfgMgr.Config().Addresses {
		if _, err := protocol.SealedURL(a); err == nil {
			out = append(out, a)
		}
	}
	return strings.Join(out, " ")
}

// enteredHosts are the names of the addresses the user entered, under which requests may come.
func (d *Daemon) enteredHosts() []string {
	var out []string
	for _, a := range d.cfgMgr.Config().Addresses {
		if sealed, err := protocol.SealedURL(a); err == nil {
			if u, err := url.Parse(sealed); err == nil {
				out = append(out, u.Hostname())
			}
		}
	}
	return out
}

// handleSealedWS takes a connection that is encrypted to the daemon's key. It lets in the same clients as handleWS.
func (d *Daemon) handleSealedWS(w http.ResponseWriter, r *http.Request) {
	d.handleNoiseWS(w, r, connMetaOf(r))
}
