//go:build !js

// Package webaddr tells addresses on the internet from those of this computer, its local network and the services of a cloud machine, for everything that opens pages for an agent.
package webaddr

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"code.dny.dev/ssrf"
)

// The range for benchmarks is no real address either, but proxies that take a computer's whole traffic answer every name with one of it.
var (
	proxyRange = netip.MustParsePrefix("198.18.0.0/15")
	public     = ssrf.New(ssrf.WithAnyPort(), ssrf.WithAllowedV4Prefixes(proxyRange), ssrf.WithAllowedV6Prefixes(ssrf.IPv6NAT64Prefix))
	// awsServices are the addresses at which a machine of AWS finds its credentials over IPv6.
	awsServices = netip.MustParsePrefix("fd00:ec2::/32")
)

// Interfaces returns the addresses of this computer, as net.InterfaceAddrs does.
type Interfaces func() ([]net.Addr, error)

// reached returns the address that a connection to ip ends at. A network with IPv6 alone reaches IPv4 through a translator (NAT64), at an address that ends in the IPv4 one.
func reached(ip netip.Addr) (to netip.Addr, translated bool) {
	ip = ip.Unmap().WithZone("")
	if !ssrf.IPv6NAT64Prefix.Contains(ip) {
		return ip, false
	}
	bytes := ip.As16()
	return netip.AddrFrom4([4]byte(bytes[12:])), true
}

// Local reports whether ip is on this computer or its local network. Public addresses can be, as a server has them, and every computer of a network with IPv6.
func Local(ip netip.Addr, interfaces Interfaces) bool {
	ip, translated := reached(ip)
	// The proxies' range is theirs only where it stands by itself.
	if public.SafeAddr(ip) != nil || translated && proxyRange.Contains(ip) {
		return true
	}
	own, err := interfaces()
	if err != nil {
		return true
	}
	return slices.ContainsFunc(own, func(a net.Addr) bool {
		prefix, err := netip.ParsePrefix(a.String())
		if err != nil {
			return false
		}
		// Of the proxies' range only the computer's own address leads to it, the others stand for names.
		addr := prefix.Addr().Unmap()
		return addr == ip || prefix.Contains(ip) && !proxyRange.Contains(addr)
	})
}

// Here reports whether a connection to ip ends at this computer itself.
func Here(ip netip.Addr, interfaces Interfaces) bool {
	ip, _ = reached(ip)
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	own, err := interfaces()
	return err != nil || slices.ContainsFunc(own, func(a net.Addr) bool {
		prefix, err := netip.ParsePrefix(a.String())
		return err == nil && prefix.Addr().Unmap().WithZone("") == ip
	})
}

// LinkLocal reports whether ip is one of the addresses at which a cloud machine finds its credentials. No page stands there, whatever the user allowed.
func LinkLocal(ip netip.Addr) bool {
	ip, _ = reached(ip)
	return ip.IsLinkLocalUnicast() || awsServices.Contains(ip)
}

// LocalName reports whether host, in lower case, says by itself that it is on this computer or its local network.
func LocalName(host string, interfaces Interfaces) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		// A proxy hands the addresses of its range out for names, so nobody has a reason to write one.
		return proxyRange.Contains(ip.Unmap()) || Local(ip, interfaces)
	}
	dot := strings.LastIndexByte(host, '.')
	if dot < 0 || dot == len(host)-1 || host[dot+1] >= '0' && host[dot+1] <= '9' {
		// No name on the internet ends in a number, but 127.1 is an address to some lookups.
		return true
	}
	return slices.ContainsFunc([]string{".localhost", ".localdomain", ".local", ".internal", ".intranet", ".corp", ".home", ".lan", ".home.arpa"}, func(end string) bool { return strings.HasSuffix(host, end) })
}

// LookUp returns the addresses of host, none when they cannot be found.
func LookUp(ctx context.Context, host string) []netip.Addr {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	return ips
}
