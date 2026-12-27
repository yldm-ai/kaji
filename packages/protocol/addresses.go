package protocol

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// SealedPath is where a daemon takes connections that are encrypted to its key (PairingOffer.DaemonPublicKey). Whoever answers there without that key learns nothing, the credential included, so an address may be tried without knowing whose it is.
const SealedPath = "/relay/ws"

// DefaultDaemonPort is the port of an address without one.
const DefaultDaemonPort = "6767"

const (
	// MaxAddresses bounds the addresses of one computer, which a QR code has to hold.
	MaxAddresses = 8
	// MaxEnteredAddresses bounds those of them the user enters.
	MaxEnteredAddresses = 4
	maxAddressChars     = 200
)

// SealedURL is the URL of the encrypted connection to a daemon at address: a host with or without a port, or the ws://, wss://, http:// or https:// URL of a proxy, whose path comes before SealedPath.
func SealedURL(address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" || len(address) > maxAddressChars || strings.ContainsAny(address, " \t\r\n,") {
		return "", fmt.Errorf("%q is not an address", address)
	}
	if ip, err := netip.ParseAddr(address); err == nil && ip.Is6() {
		address = "[" + address + "]"
	}
	raw, bare := address, !strings.Contains(address, "://")
	if bare {
		raw = "ws://" + address
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%q is not an address", address)
	}
	switch u.Scheme {
	case "ws", "wss":
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("%q cannot be used here: enter a host, or a URL that begins with ws, wss, http or https", address)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || bare && u.Path != "" {
		return "", fmt.Errorf("%q has more than an address", address)
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if ip, err := netip.ParseAddr(host); err == nil && (ip.IsUnspecified() || ip.IsMulticast()) || host == "" || strings.ContainsAny(host, "*%") {
		return "", fmt.Errorf("%q is no address of one computer", address)
	}
	if port == "" && bare {
		port = DefaultDaemonPort
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("%q has no valid port", address)
		}
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	path := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), SealedPath)
	path = strings.TrimRight(strings.TrimSuffix(path, "/ws"), "/")
	return u.Scheme + "://" + u.Host + path + SealedPath, nil
}

// CheckAddresses refuses addresses under which no other device can reach a daemon.
func CheckAddresses(addresses []string) error {
	if len(addresses) > MaxEnteredAddresses {
		return fmt.Errorf("a computer can have %d addresses of yours", MaxEnteredAddresses)
	}
	for _, a := range addresses {
		sealed, err := SealedURL(a)
		if err != nil {
			return err
		}
		if u, _ := url.Parse(sealed); strings.HasSuffix(u.Hostname(), ".localhost") || isLoopback(u.Hostname()) {
			return errors.New("another device cannot use an address of this computer for itself, such as " + a)
		}
	}
	return nil
}

// SealedURLs reads the addresses of a pairing offer or of the server info, which come from outside: it leaves out what is no address and what is there twice.
func SealedURLs(addresses string) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range strings.Fields(addresses) {
		if u, err := SealedURL(a); err == nil && !seen[u] && len(out) < MaxAddresses {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}
