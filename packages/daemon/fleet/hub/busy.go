//go:build !js

package hub

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	// resolveTimeout bounds resolving an SSH alias before probing TCP reachability.
	resolveTimeout = 3 * time.Second
	// reachTimeout bounds the TCP check whether a computer takes connections.
	reachTimeout = 5 * time.Second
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
	reason := offlineReason(err)
	if ranOutOfTime(err) {
		if takesConnections(ctx, address) {
			busy, reason = time.Since(since) < linkBusyLimit, busyMessage
		} else if to := unansweredAddress(address); to != "" {
			reason = "nothing answers at " + to
		}
	}
	l.mu.Lock()
	// It stays set after the limit: only an answer makes the host busy anew.
	if busy {
		l.busySince = since
	}
	l.mu.Unlock()
	if busy {
		l.set(LinkBusy, reason)
	} else {
		l.set(LinkOffline, reason)
	}
	return busy
}

// unansweredAddress is the address to name for a host that let the time of an attempt run out. The error does not have it, because the attempt ends by its own deadline and not by one of the system. It is empty for ssh, which says itself what it could not reach, as that may be a computer on the way.
func unansweredAddress(rawURL string) string {
	if strings.HasPrefix(rawURL, "ssh://") {
		return ""
	}
	return dialAddress(context.Background(), strings.TrimSpace(rawURL))
}

// offlineReason says in plain words why a host is away, for the lists of hosts and for a command that is refused because of it. What the libraries say names the steps of the connection and not what happened.
func offlineReason(err error) string {
	if closed, ok := errors.AsType[websocket.CloseError](err); ok && closed.Reason != "" {
		return "it ended the connection: " + closed.Reason
	}
	if missing, ok := errors.AsType[*net.DNSError](err); ok && missing.IsNotFound {
		return "the name " + missing.Name + " is unknown"
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" && op.Addr != nil {
		switch {
		case errors.Is(err, syscall.ECONNREFUSED):
			return "no daemon listens at " + op.Addr.String() + " (connection refused)"
		case ranOutOfTime(err):
			return "nothing answers at " + op.Addr.String()
		}
	}
	return err.Error()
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

// ranOutOfTime reports whether err says that nothing came in time, and not that something was refused.
func ranOutOfTime(err error) bool {
	if errors.Is(err, client.ErrSilent) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	// ssh gives up by itself while the other side has not greeted it or sshd is overloaded.
	var failed *sshtunnel.BootstrapError
	if errors.As(err, &failed) && failed.Code == sshtunnel.ErrUnreachable {
		detail := strings.ToLower(failed.Detail)
		return strings.Contains(detail, "timed out") ||
			strings.Contains(detail, "banner exchange") ||
			strings.Contains(detail, "kex_exchange_identification")
	}
	return false
}

// takesConnections reports whether something at the address of a host accepts a TCP connection. A host that is only reached through another one, as with ProxyJump, counts as one that does not.
func takesConnections(ctx context.Context, rawURL string) bool {
	rctx, rcancel := context.WithTimeout(ctx, resolveTimeout)
	address := dialAddress(rctx, strings.TrimSpace(rawURL))
	rcancel()
	if address == "" {
		return false
	}
	dctx, dcancel := context.WithTimeout(ctx, reachTimeout)
	defer dcancel()
	conn, err := (&net.Dialer{}).DialContext(dctx, "tcp", address)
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
