package state

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// regainGrace is how long a host may be out of reach before the app calls it offline: a dial that runs into its limit of 10 seconds, the wait after it, and the next dial. A phone loses its connection whenever it changes the network or the system suspends the app, and has it back sooner.
const regainGrace = 20 * time.Second

// silentGrace is how long a connection lost while the app was in the background or right after it returned keeps showing as connected while it reconnects, so minimizing and reopening the app does not flash reconnecting or offline.
const silentGrace = 5 * time.Second

func (s *AppState) stopRegainTimers() {
	if s.regainStop != nil {
		s.regainStop()
		s.regainStop = nil
	}
	if s.silentStop != nil {
		s.silentStop()
		s.silentStop = nil
	}
}

func (s *AppState) armRegainTimers() {
	s.stopRegainTimers()
	if s.inBG.Load() {
		return
	}
	// The timers belong to the app: ones of the effect that calls this would end with its next run, at the next change of the status, and the host would never count as offline.
	s.Scope.Run(func() {
		if s.regaining.GetUntracked() {
			s.regainStop = s.Scope.AfterFunc(regainGrace, func() {
				s.regainStop = nil
				s.endSilent()
				s.regaining.Set(false)
			})
		}
		if s.silent.GetUntracked() {
			s.silentStop = s.Scope.AfterFunc(silentGrace, func() {
				s.silentStop = nil
				s.silent.Set(false)
			})
		}
	})
}

// regain starts regainGrace, over again if it runs.
func (s *AppState) regain() { s.startRegain(false) }

// startRegain starts regainGrace, and when quiet also silentGrace so a resume reconnect does not flash connecting. While the app is in the background, the timers wait until it returns.
func (s *AppState) startRegain(quiet bool) {
	s.stopRegainTimers()
	s.regaining.Set(true)
	s.silent.Set(quiet)
	s.armRegainTimers()
}

// endSilent ends silentGrace, leaving regainGrace alone while fresh lists arrive.
func (s *AppState) endSilent() {
	if s.silentStop != nil {
		s.silentStop()
		s.silentStop = nil
	}
	s.silent.Set(false)
}

// endRegain ends regainGrace and silentGrace, as when only the user can bring the host back.
func (s *AppState) endRegain() {
	s.stopRegainTimers()
	s.silent.Set(false)
	s.regaining.Set(false)
}

// justResumed reports whether the app left LifecycleBackground within silentGrace (UI goroutine).
func (s *AppState) justResumed() bool {
	return !s.resumedAt.IsZero() && s.Scope.Now().Sub(s.resumedAt) < silentGrace
}

// justResumedWall reports whether the app left LifecycleBackground within silentGrace on wall time (safe from any goroutine).
func (s *AppState) justResumedWall() bool {
	at := s.resumedWall.Load()
	return at != 0 && time.Since(time.Unix(0, at)) < silentGrace
}

// Regaining reports whether the connection was lost, or the app started or came back, so recently that a host that does not answer is not offline yet (tracked). It can outlast the moment the host answers, while its lists are on their way.
func (s *AppState) Regaining() bool { return s.regaining.Get() }

// Connected reports whether the active host answers (tracked). It runs its reader again for every new connection, also for one that took the place of another while ConnStatus stayed "connected": what was asked for or subscribed to on the one before is lost with it.
func (s *AppState) Connected() bool {
	s.ConnGen.Get()
	return s.ConnStatus.Get() == "connected"
}

// SilentResuming reports whether a connection lost around a background suspend is reconnecting without flashing connecting or offline (tracked).
func (s *AppState) SilentResuming() bool {
	return s.ConnStatus.Get() != "connected" && s.ActiveHostID.Get() != "" && s.silent.Get()
}

// Unreachable reports whether the active host is out of reach for longer than getting the connection back takes (tracked). What needs the connection asks ConnStatus.
func (s *AppState) Unreachable() bool {
	return s.ConnStatus.Get() != "connected" && !s.regaining.Get()
}

// ActiveHostAway reports that the active host itself is gone (tracked): the app cannot reach it while another host answers it directly. While none does, it may be only this device that is offline, and nobody has said that the host is.
func (s *AppState) ActiveHostAway() bool {
	return s.Unreachable() && slices.ContainsFunc(s.RemoteHosts(), func(h RemoteHost) bool { return !h.Hub && h.Status == RemoteOnline })
}

// ShownStatus is ConnStatus as the user reads it: "connected" during a silent resume reconnect, "connecting" while a lost connection is being regained (tracked).
func (s *AppState) ShownStatus() string {
	status := s.ConnStatus.Get()
	if status != "connected" && s.ActiveHostID.Get() != "" {
		if s.silent.Get() {
			return "connected"
		}
		if s.regaining.Get() {
			return "connecting"
		}
	}
	return status
}

// isHostKnownOnline reports whether host is currently known reachable from remote or linked host state before switching to it (UI goroutine).
func (s *AppState) isHostKnownOnline(host HostEntry) bool {
	remotes := s.RemoteSessions.GetUntracked()
	if h, ok := remotes[host.ID]; ok && h.Status != RemoteOffline {
		return true
	}
	if host.ServerID != "" {
		for _, h := range remotes {
			if h.ServerID == host.ServerID && h.Status != RemoteOffline {
				return true
			}
		}
	}
	if host.Transport == protocol.SessionTransportVia {
		for _, c := range core.Untracked(s.Scope, s.linkedHosts) {
			if (c.ID == host.ID || host.ServerID != "" && c.ServerID == host.ServerID) && c.Status == "online" {
				return true
			}
		}
	}
	return false
}

// watchLost keeps LostAt: when the active host's connection dropped, the zero time while it holds or before it first came up. It gives the connection regainGrace to come back after a drop, after the start of the app and after its return from the background.
func (s *AppState) watchLost(cx *core.Scope) {
	host, up := "", false
	hidden := false
	cx.Effect(func() {
		hides := cx.Env().Lifecycle() == core.LifecycleBackground
		s.inBG.Store(hides)
		cx.Untrack(func() {
			switch {
			case !hidden && hides:
				// Pause grace timers while suspended so an idle minimize never expires into an offline flash before reopen.
				s.stopRegainTimers()
				s.mu.Lock()
				if s.client == nil && s.reconnectSeq != 0 && s.retrySeq != s.reconnectSeq {
					s.dialInBG = true
				}
				s.mu.Unlock()
			case hidden && !hides:
				s.resumedAt = cx.Now()
				s.resumedWall.Store(time.Now().UnixNano())
				if !s.connStopped {
					if id := s.ActiveHostID.Get(); id != "" && s.ConnStatus.Get() != "connected" {
						s.startRegain(s.silent.Get())
					} else if s.regaining.Get() || s.silent.Get() {
						s.armRegainTimers()
					}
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
				quiet := s.switchingOnline
				s.switchingOnline = false
				switch {
				case quiet && status != "connected":
					s.startRegain(true)
				case host == "" && status != "connected":
					s.endSilent()
					s.regain()
				default:
					s.endRegain()
				}
				host, up = id, false
				s.LostAt.Set(time.Time{})
			}
			switch {
			case status == "connected":
				up = true
				s.LostAt.Set(time.Time{})
				s.endSilent()
			case up:
				up = false
				s.LostAt.Set(cx.Now())
				s.startRegain(s.inBG.Load() || s.justResumed())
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
	check := func(requireOnline, fromBackground bool) {
		// Without a network nothing answers. The check runs once it is back, which it takes a moment to be after a sleep.
		if requireOnline && !cx.Env().Network().Online {
			return
		}
		s.checkConnections(fromBackground)
	}
	cx.OnNetworkChange(func(core.Network) { check(true, false) })
	wakes, hidden := 0, false
	cx.Effect(func() {
		n, hides := desktop.SystemWakes(cx), cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			if hidden && !hides {
				// On phones the network watcher may report its old offline value while the app is being resumed.
				check(false, true)
			} else if n != wakes {
				check(true, false)
			}
			wakes, hidden = n, hides
		})
	})
}

// checkConnections asks the connected computers for an answer, so that a dead connection is replaced, and dials those at once that wait for their next try or had a dial frozen in the background. A host that needs the user is left alone.
func (s *AppState) checkConnections(fromBackground bool) {
	s.mu.Lock()
	cl, id := s.client, s.clientHostID
	waiting := s.retrySeq != 0 && s.retrySeq == s.reconnectSeq
	frozenDial := fromBackground && cl == nil && s.dialInBG && s.reconnectSeq != 0 && !s.connStopped
	// The next check, which can follow at once, leaves the dial alone that this one starts.
	s.retrySeq = 0
	if frozenDial {
		s.dialInBG = false
	}
	s.mu.Unlock()
	if waiting || frozenDial {
		s.redial(1)
	} else if cl != nil {
		if id == localHostID {
			if fromBackground {
				s.RefreshHubHosts()
			}
		} else {
			host := s.dialed.GetUntracked()
			var onAlive func()
			if fromBackground {
				onAlive = s.RefreshHubHosts
			}
			s.checkConnection(cl, host, func(transport relay.Transport, answered <-chan struct{}) {
				s.replaceHost(host, cl, transport, answered)
			}, onAlive)
		}
	}
	via := s.activeVia()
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
		case id == localHostID:
			if fromBackground && id == via {
				s.RefreshHubHosts()
			}
		default:
			cl := b.cli
			host := b.host
			var onAlive func()
			if fromBackground && id == via {
				onAlive = s.RefreshHubHosts
			}
			s.checkConnection(cl, host, func(transport relay.Transport, _ <-chan struct{}) {
				s.hostExt.keepReady(host.ID, transport)
				next()
				cl.Drop()
			}, onAlive)
		}
	}
}

// checkConnection asks host for an answer over cl. When none comes at once, it dials beside the check, and whichever is ready first is the connection to go on with: replace runs with the freshly dialed transport. When the existing connection answers instead, onAlive (if non-nil) runs so stale lists missed while suspended are refreshed.
func (s *AppState) checkConnection(cl *client.Client, host HostEntry, replace func(relay.Transport, <-chan struct{}), onAlive func()) {
	answered := cl.Probe(probeLimit)
	if answered == nil {
		return
	}
	if host.Transport == HostTransportSSH {
		if onAlive != nil {
			go func() {
				select {
				case <-answered:
					onAlive()
				case <-time.After(probeLimit):
				}
			}()
		}
		return
	}
	go func() {
		select {
		case <-answered:
			if onAlive != nil {
				onAlive()
			}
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
			if onAlive != nil {
				onAlive()
			}
		default:
			replace(transport, answered)
		}
	}()
}

func (s *AppState) dialBeside(ctx context.Context, host HostEntry) (relay.Transport, error) {
	url, err := s.resolveDialURL(host)
	if err != nil {
		return nil, err
	}
	if dial := s.hostDialer(host); dial != nil {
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

// dialerFor is the way to host for a client: the connection that checkConnection made, or a new one.
func (s *AppState) dialerFor(host HostEntry) func(context.Context) (relay.Transport, error) {
	if transport := s.hostExt.takeReady(host.ID, nil); transport != nil {
		return s.dialerWith(host, transport)
	}
	return s.hostDialer(host)
}

// dialerWith gives transport to the first dial only. A client dials again for the page of the phone, for tunnels and for the remote desktop (client.OpenTransport), and each of these needs a connection of its own.
func (s *AppState) dialerWith(host HostEntry, transport relay.Transport) func(context.Context) (relay.Transport, error) {
	var used atomic.Bool
	return func(ctx context.Context) (relay.Transport, error) {
		if used.CompareAndSwap(false, true) {
			return transport, nil
		}
		return s.dialBeside(ctx, host)
	}
}
