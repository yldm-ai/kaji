package state

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay"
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

const (
	// lanRoadWait is how long a way over the local network waits for the answer about access before it is tried without one. The other ways do not wait for it.
	lanRoadWait = 3 * time.Second
	// lanOnlyWait is the same for a computer that has no other way, whose first connection shows the system's prompt.
	lanOnlyWait = 10 * time.Second
	// lanAnswerLimit ends a request that the system never answers, so that a later connection asks again.
	lanAnswerLimit = 3 * time.Minute
)

// localNetworkAccess is what the app knows of its access to the local network. One request at a time asks for it, and every connection waits for the same answer.
type localNetworkAccess struct {
	mu sync.Mutex
	// granted holds for this run. A refusal is asked again, as the user can take it back in the settings.
	granted bool
	asking  *localNetworkRequest
	// ask stands in for the system's prompt in tests.
	ask func(answer func(core.PermissionStatus))
}

type localNetworkRequest struct {
	done   chan struct{} // closed with the answer
	status core.PermissionStatus
	// missed says that a connection was tried without the answer.
	missed bool
}

// localNetworkAllowed asks for Local Network access before a connection to a daemon on the local network, as iOS fails such connections until the user allows it and never tells the app why. It reports false only when the user has refused. The system says nothing while its prompt waits and, where it cannot find out, for minutes, so after wait the connection goes ahead without an answer.
func (s *AppState) localNetworkAllowed(ctx context.Context, wait time.Duration) bool {
	l := &s.localNetwork
	l.mu.Lock()
	if l.granted {
		l.mu.Unlock()
		return true
	}
	req := l.asking
	if req == nil {
		req = &localNetworkRequest{done: make(chan struct{})}
		l.asking = req
		answer := func(st core.PermissionStatus) { s.localNetworkAnswered(req, st) }
		ask := l.ask
		if ask == nil {
			ask = func(answer func(core.PermissionStatus)) {
				s.Scope.Post(func() { s.Scope.RequestPermission(core.PermissionLocalNetwork, answer) })
			}
		}
		time.AfterFunc(lanAnswerLimit, func() { answer(core.PermissionUnknown) })
		go ask(answer)
	}
	l.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-req.done:
		return req.status != core.PermissionDenied
	case <-timer.C:
	case <-ctx.Done():
	}
	l.mu.Lock()
	req.missed = true
	l.mu.Unlock()
	return true
}

func (s *AppState) localNetworkAnswered(req *localNetworkRequest, st core.PermissionStatus) {
	l := &s.localNetwork
	l.mu.Lock()
	if l.asking != req {
		l.mu.Unlock()
		return
	}
	l.asking = nil
	l.granted = st.Allowed()
	retry := l.granted && req.missed
	req.status = st
	close(req.done)
	l.mu.Unlock()
	if !retry {
		return
	}
	// What was tried while the prompt was open has failed, and need not wait for its next turn.
	s.Scope.Post(func() {
		if s.Client() == nil {
			s.checkConnections(false)
		}
	})
}

var errLocalNetworkDenied = errors.New("the app may not use the local network")

// overLAN has way, if it leads over the local network, wait for the access to it. It is part of the way, so that the others are tried meanwhile.
func (s *AppState) overLAN(way client.Road) client.Road {
	if lanHost(way.Name) == "" {
		return way
	}
	return client.Road{Name: way.Name, Dial: func(ctx context.Context) (relay.Transport, error) {
		if !s.localNetworkAllowed(ctx, lanRoadWait) {
			return nil, errLocalNetworkDenied
		}
		return way.Dial(ctx)
	}}
}
