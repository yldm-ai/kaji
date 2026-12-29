package state

import (
	"net/netip"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// looksLikeIP quickly filters out hostnames that cannot be IPv4 or IPv6 literals so netip.ParseAddr never allocates a parseAddrError on regular domain names.
func looksLikeIP(h string) bool {
	if len(h) == 0 {
		return false
	}
	if strings.IndexByte(h, ':') >= 0 {
		return true
	}
	if h[0] < '0' || h[0] > '9' {
		return false
	}
	for i := 1; i < len(h); i++ {
		b := h[i]
		if (b < '0' || b > '9') && b != '.' {
			return false
		}
	}
	return true
}

// lanHost is the host of a direct daemon URL on the local network: a private or link-local address or a .local name, which iOS 14+ and macOS 15+ keep from the app until the user allows Local Network access. Loopback, public and Tailscale addresses answer "".
func lanHost(rawURL string) string {
	_, h, ok := URLHost(rawURL)
	if !ok || h == "" {
		return ""
	}
	if len(h) >= 6 && strings.EqualFold(h[len(h)-6:], ".local") {
		return h
	}
	if !looksLikeIP(h) {
		return ""
	}
	ip, err := netip.ParseAddr(h)
	if err != nil {
		return ""
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return h
	}
	return ""
}

// localNetworkAllowed asks for Local Network access before a connection to a daemon on the local network, as iOS fails such connections until the user allows it and never tells the app why. It blocks the connecting goroutine while the system's prompt waits for the user, and reports false only when the user has refused; a platform that cannot tell, or a prompt nobody answers, lets the dial go ahead.
func (s *AppState) localNetworkAllowed() bool {
	s.mu.Lock()
	known := s.localNetworkOK
	s.mu.Unlock()
	if known {
		return true
	}
	answer := make(chan core.PermissionStatus, 1)
	s.Scope.Post(func() {
		s.Scope.RequestPermission(core.PermissionLocalNetwork, func(st core.PermissionStatus) { answer <- st })
	})
	select {
	case st := <-answer:
		if st == core.PermissionDenied {
			return false
		}
		if st.Allowed() {
			s.mu.Lock()
			s.localNetworkOK = true
			s.mu.Unlock()
		}
	case <-time.After(3 * time.Minute):
	}
	return true
}
