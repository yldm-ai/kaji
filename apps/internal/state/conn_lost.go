package state

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// regainGrace is how long a host may be out of reach before the app calls it offline: a dial that runs into its limit of 10 seconds, the wait after it, and the next dial. A phone loses its connection whenever it changes the network or the system suspends the app, and has it back sooner.
const regainGrace = 20 * time.Second

// regain starts regainGrace, over again if it runs.
func (s *AppState) regain() {
	s.endRegain()
	s.regaining.Set(true)
	// The timer belongs to the app: one of the effect that calls this would end with its next run, at the next change of the status, and the host would never count as offline.
	s.Scope.Run(func() {
		s.regainStop = s.Scope.AfterFunc(regainGrace, func() { s.regaining.Set(false) })
	})
}

// endRegain ends regainGrace, as when only the user can bring the host back.
func (s *AppState) endRegain() {
	if s.regainStop != nil {
		s.regainStop()
		s.regainStop = nil
	}
	s.regaining.Set(false)
}

// Regaining reports whether the connection was lost, or the app started or came back, so recently that a host that does not answer is not offline yet (tracked). It can outlast the moment the host answers, while its lists are on their way.
func (s *AppState) Regaining() bool { return s.regaining.Get() }

// Unreachable reports whether the active host is out of reach for longer than getting the connection back takes (tracked). What needs the connection asks ConnStatus.
func (s *AppState) Unreachable() bool {
	return s.ConnStatus.Get() != "connected" && !s.regaining.Get()
}

// ShownStatus is ConnStatus as the user reads it: "connecting" while a lost connection is being regained (tracked).
func (s *AppState) ShownStatus() string {
	status := s.ConnStatus.Get()
	if status != "connected" && s.ActiveHostID.Get() != "" && s.regaining.Get() {
		return "connecting"
	}
	return status
}

// watchLost keeps LostAt: when the active host's connection dropped, the zero time while it holds or before it first came up. It gives the connection regainGrace to come back after a drop, after the start of the app and after its return from the background.
func (s *AppState) watchLost(cx *core.Scope) {
	host, up := "", false
	hidden := false
	cx.Effect(func() {
		hides := cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			if hidden && !hides && !s.connStopped {
				if id := s.ActiveHostID.Get(); id != "" && s.ConnStatus.Get() != "connected" {
					s.regain()
				}
				s.regainRemoteHosts()
			}
			hidden = hides
		})
	})
	cx.Effect(func() {
		id, status := s.ActiveHostID.Get(), s.ConnStatus.Get()
		cx.Untrack(func() {
			if id != host {
				if host == "" && status != "connected" {
					s.regain()
				}
				host, up = id, false
				s.LostAt.Set(time.Time{})
			}
			switch {
			case status == "connected":
				up = true
				s.LostAt.Set(time.Time{})
			case up:
				up = false
				s.LostAt.Set(cx.Now())
				s.regain()
			}
		})
	})
}

// reconnectGrace is how long after a drop failed retries still count as reconnecting, so that a daemon that restarts does not show an error.
const reconnectGrace = 5 * time.Second

// dialReason is err as the user reads it in one line. When the network failed, that is what the system said, without the layers that passed it on, which would push it out of sight.
func dialReason(err error) string {
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Error()
	}
	var unreachable *anytls.UnreachableError
	if errors.As(err, &unreachable) {
		return unreachable.Error()
	}
	var name *client.HostNameError
	if errors.As(err, &name) {
		return name.Error()
	}
	return err.Error()
}

// hostNameHelp says what brings a computer back that answers but not to the name in its address, or "".
func (s *AppState) hostNameHelp(err error) string {
	var name *client.HostNameError
	if !errors.As(err, &name) {
		return ""
	}
	return locales.ConnHostName(s.Scope, name.Name)
}

// connFailed shows why attempt of dial seq failed; again tells whether the app keeps trying. A retry it made by itself shows the failure only once the host has been away for reconnectGrace.
func (s *AppState) connFailed(seq uint64, help, detail string, attempt int, again bool) {
	if s.shownDial != seq {
		return
	}
	s.ConnLog.add(s.Scope.WallTime(), "failed: "+detail)
	// The app dials again and again, and one line for each reason is enough.
	if detail != s.ConnError.GetUntracked() {
		slog.Warn("No connection", "host", s.ActiveHostID.GetUntracked(), "err", detail)
	}
	s.ConnHelp.Set(help)
	s.ConnError.Set(detail)
	s.connStopped = !again
	if !again || help != "" {
		s.endRegain()
	}
	if lost := s.LostAt.GetUntracked(); again && attempt > 0 && !lost.IsZero() && s.Scope.Now().Sub(lost) < reconnectGrace {
		return
	}
	s.ConnStatus.Set("error")
}

// retryStopped dials a host that only the user can bring back once more whenever they come back to the app: they may have fixed it meanwhile.
func (s *AppState) retryStopped(cx *core.Scope) {
	away := false
	cx.Effect(func() {
		// On a computer the app that loses the focus, as to a terminal, is inactive and not in the background.
		leaves := cx.Env().Lifecycle() != core.LifecycleActive
		cx.Untrack(func() {
			if away && !leaves && s.connStopped {
				s.redial(1)
			}
			away = leaves
		})
	})
}

// probeLimit is how long a computer may take to answer once this one woke up or changed its network.
const probeLimit = 5 * time.Second

// probeHeadStart is how long the connection there is may take to answer before another one is dialed beside it. A living one hardly ever needs that long.
const probeHeadStart = 500 * time.Millisecond

// checkAfterWake checks the connections whenever this computer wakes up or changes its network, and when the app comes back from the background, where a phone suspends it. A connection that died meanwhile would otherwise count as connected for up to 40 seconds. A phone's network flag can still say offline for the first foreground pass, so that pass probes anyway.
func (s *AppState) checkAfterWake(cx *core.Scope) {
	check := func(requireOnline bool) {
		// Without a network nothing answers. The check runs once it is back, which it takes a moment to be after a sleep.
		if requireOnline && !cx.Env().Network().Online {
			return
		}
		s.checkConnections()
	}
	cx.OnNetworkChange(func(core.Network) { check(true) })
	wakes, hidden := 0, false
	cx.Effect(func() {
		n, hides := desktop.SystemWakes(cx), cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			if hidden && !hides {
				// On phones the network watcher may report its old offline value while the app is being resumed.
				check(false)
			} else if n != wakes {
				check(true)
			}
			wakes, hidden = n, hides
		})
	})
}

// checkConnections asks the connected computers for an answer, so that a dead connection is replaced, and dials those at once that wait for their next try. A running dial goes on, and a host that needs the user is left alone.
func (s *AppState) checkConnections() {
	s.mu.Lock()
	cl, id := s.client, s.clientHostID
	waiting := s.retrySeq != 0 && s.retrySeq == s.reconnectSeq
	// The next check, which can follow at once, leaves the dial alone that this one starts.
	s.retrySeq = 0
	s.mu.Unlock()
	if waiting {
		s.redial(1)
	} else if cl != nil && id != localHostID {
		s.checkConnection(cl, s.dialed.GetUntracked(), func() {
			s.Scope.Post(func() {
				s.mu.Lock()
				stays := s.client != cl && s.client != nil || s.clientHostID != id
				s.mu.Unlock()
				if !stays {
					s.redial(1)
				}
			})
		})
	}
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	for id, b := range s.hostExt.bg {
		next := func() {
			select {
			case b.wake <- struct{}{}:
			default:
			}
		}
		switch {
		case b.cli == nil:
			next()
		case id != localHostID:
			cl := b.cli
			s.checkConnection(cl, b.host, func() {
				next()
				cl.Drop()
			})
		}
	}
}

// checkConnection asks host for an answer over cl. When none comes at once, it dials beside the check, and whichever is ready first is the connection to go on with: replace runs with a new one waiting for the next dial (dialerFor).
func (s *AppState) checkConnection(cl *client.Client, host HostEntry, replace func()) {
	answered := cl.Probe(probeLimit)
	if answered == nil || host.Transport == HostTransportSSH {
		return
	}
	go func() {
		select {
		case <-answered:
			return
		case <-time.After(probeHeadStart):
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		go func() {
			select {
			case <-answered:
				cancel()
			case <-ctx.Done():
			}
		}()
		transport, err := s.dialBeside(ctx, host)
		if err != nil {
			return
		}
		select {
		case <-answered:
			_ = transport.Close(websocket.StatusNormalClosure, "not needed")
		default:
			s.hostExt.keepReady(host.ID, transport)
			replace()
		}
	}()
}

func (s *AppState) dialBeside(ctx context.Context, host HostEntry) (relay.Transport, error) {
	url, err := s.resolveDialURL(host)
	if err != nil {
		return nil, err
	}
	if dial := s.hostDialer(host, false); dial != nil {
		return dial(ctx)
	}
	return client.DialTransport(ctx, url)
}

// keepReady keeps a connection to hostID for the next dial, which follows at once.
func (x *hostExtState) keepReady(hostID string, transport relay.Transport) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.ready == nil {
		x.ready = map[string]relay.Transport{}
	}
	if old := x.ready[hostID]; old != nil {
		_ = old.Close(websocket.StatusNormalClosure, "not needed")
	}
	x.ready[hostID] = transport
	time.AfterFunc(probeLimit, func() {
		if x.takeReady(hostID, transport) != nil {
			_ = transport.Close(websocket.StatusNormalClosure, "not needed")
		}
	})
}

// takeReady gives the connection to hostID away that waits for a dial, if it is only one or any.
func (x *hostExtState) takeReady(hostID string, only relay.Transport) relay.Transport {
	x.mu.Lock()
	defer x.mu.Unlock()
	transport := x.ready[hostID]
	if transport == nil || only != nil && only != transport {
		return nil
	}
	delete(x.ready, hostID)
	return transport
}

// dialerFor is hostDialer, or takes the connection that checkConnection made.
func (s *AppState) dialerFor(host HostEntry, noLAN bool) func(context.Context) (relay.Transport, error) {
	if transport := s.hostExt.takeReady(host.ID, nil); transport != nil {
		return func(context.Context) (relay.Transport, error) { return transport, nil }
	}
	return s.hostDialer(host, noLAN)
}
