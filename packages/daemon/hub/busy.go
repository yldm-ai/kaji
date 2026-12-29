//go:build !js

package hub

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	// reachTimeout bounds the check whether a computer takes connections.
	reachTimeout = 3 * time.Second
	// busyConnectTimeout takes the place of linkConnectTimeout for a busy host, which needs longer for each step.
	busyConnectTimeout = 30 * time.Second
	busyMessage        = "the computer is on, but its daemon does not answer in time; it may be out of CPU"
)

// linkBusyLimit is how long a host may count as busy. One that says nothing for longer needs somebody to look at it, whatever the reason.
var linkBusyLimit = 5 * time.Minute

// lost records that l has no connection because of err, and whether the host is busy or away. A computer without CPU time for its daemon still takes connections, which is the work of its kernel, while one that is off or without a network does not, and one without a daemon refuses them.
func (l *hostLink) lost(ctx context.Context, err error) (busy bool) {
	l.mu.Lock()
	since, address := l.busySince, l.cfg.URL
	l.mu.Unlock()
	if since.IsZero() {
		since = time.Now()
	}
	busy = ranOutOfTime(err) && time.Since(since) < linkBusyLimit && takesConnections(ctx, address)
	l.mu.Lock()
	// It stays set after the limit: only an answer makes the host busy anew.
	if busy {
		l.busySince = since
	}
	l.mu.Unlock()
	if busy {
		l.set(LinkBusy, busyMessage)
	} else {
		l.set(LinkOffline, err.Error())
	}
	return busy
}

func (l *hostLink) busy() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status == LinkBusy
}

// Busy reports whether the host is on but too slow to answer.
func (m *LinkManager) Busy(id string) bool {
	m.mu.RLock()
	l := m.links[id]
	m.mu.RUnlock()
	return l != nil && l.busy()
}

// ranOutOfTime reports whether err says that nothing came, and not that something was refused.
func ranOutOfTime(err error) bool {
	if errors.Is(err, client.ErrSilent) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	// ssh gives up by itself while the other side has not greeted it.
	var failed *sshtunnel.BootstrapError
	return errors.As(err, &failed) && failed.Code == sshtunnel.ErrUnreachable && strings.Contains(strings.ToLower(failed.Detail), "timed out")
}

// takesConnections reports whether something at the address of a host accepts a TCP connection. A host that is only reached through another one, as with ProxyJump, counts as one that does not.
func takesConnections(ctx context.Context, rawURL string) bool {
	ctx, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	address := dialAddress(ctx, strings.TrimSpace(rawURL))
	if address == "" {
		return false
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// dialAddress is the host:port that a link to rawURL connects to first, or empty.
func dialAddress(ctx context.Context, rawURL string) string {
	switch {
	case strings.HasPrefix(rawURL, "ssh://"):
		t, err := sshtunnel.ParseURI(rawURL)
		if err == nil {
			t, err = sshtunnel.Resolve(ctx, t)
		}
		if err != nil {
			return ""
		}
		port := t.SSHPort
		if port == 0 {
			port = 22
		}
		return net.JoinHostPort(t.Host[strings.LastIndexByte(t.Host, '@')+1:], strconv.Itoa(port))
	case anytls.IsURI(rawURL):
		t, err := anytls.ParseURI(rawURL)
		if err != nil {
			return ""
		}
		return t.Server
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "wss" || u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}
