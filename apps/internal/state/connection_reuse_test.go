//go:build !js && !ios && !android

package state

import (
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Tapping a session may ask for its host again; an active connection must be kept.
func TestConnectHostReusesConnectedClient(t *testing.T) {
	d, _ := startPairingDaemon(t)
	s, app := startPairingPhone(t)
	host := HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()}
	app.Post(func() { s.ConnectHost(host) })
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	first, generation := s.Client(), s.ConnGen.GetUntracked()
	app.Post(func() { s.ConnectHost(host) })
	app.Settle()
	if s.Client() != first {
		t.Fatal("reusing the host replaced the active client")
	}
	if got := s.ConnGen.GetUntracked(); got != generation {
		t.Fatalf("reusing the host advanced ConnGen from %d to %d", generation, got)
	}
}

// A paired host replaces its one-time invitation token with an issued device credential during connect.
// Subsequent ConnectHost calls with the saved entry (issued token), an empty token, or a populated ServerID must reuse the live client.
func TestConnectHostReusesPairedHostAfterIssuedCredential(t *testing.T) {
	d, _ := startPairingDaemon(t)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	s, app := startPairingPhone(t)
	app.Post(func() { _ = s.AddHostFromPairing(inv.Link, "Laptop") })
	app.WaitUntil(20*time.Second, func() bool {
		if s.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		hosts := s.Hosts.GetUntracked()
		return len(hosts) == 1 && hosts[0].Token != "" && !strings.HasPrefix(hosts[0].Token, protocol.InvitationTokenPrefix)
	})
	saved := s.Hosts.GetUntracked()[0]
	first, generation := s.Client(), s.ConnGen.GetUntracked()
	serverID := first.ServerInfo().ServerID

	for _, tc := range []struct {
		name string
		host HostEntry
	}{
		{"saved entry with issued token", saved},
		{"same host with ServerID populated", func() HostEntry { h := saved; h.ServerID = serverID; return h }()},
		{"same host with empty token", func() HostEntry { h := saved; h.Token = ""; return h }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.ConnectHost(tc.host)
			}()
			app.WaitUntil(10*time.Second, func() bool {
				select {
				case <-done:
					return true
				default:
					return false
				}
			})
			app.Settle()
			if s.Client() != first {
				t.Fatalf("%s: replaced the active client", tc.name)
			}
			if got := s.ConnGen.GetUntracked(); got != generation {
				t.Fatalf("%s: advanced ConnGen from %d to %d", tc.name, generation, got)
			}
			if got := s.ConnStatus.GetUntracked(); got != "connected" {
				t.Fatalf("%s: ConnStatus=%q, want connected", tc.name, got)
			}
		})
	}
}

// Reconnecting with the same host entry once ServerID is populated must reuse the live client when it matches ServerInfo().ServerID,
// and must redial when ServerID points to a different daemon.
func TestConnectHostReusesSameHostWhenServerIDPopulated(t *testing.T) {
	d, _ := startPairingDaemon(t)
	s, app := startPairingPhone(t)
	host := HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()}
	app.Post(func() { s.ConnectHost(host) })
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	first, generation := s.Client(), s.ConnGen.GetUntracked()
	serverID := first.ServerInfo().ServerID
	if serverID == "" {
		t.Fatal("daemon reported empty ServerID")
	}

	matching := host
	matching.ServerID = serverID
	app.Post(func() { s.ConnectHost(matching) })
	app.Settle()
	if s.Client() != first || s.ConnGen.GetUntracked() != generation {
		t.Fatalf("matching ServerID redialed: sameClient=%v gen=%d (want %d)", s.Client() == first, s.ConnGen.GetUntracked(), generation)
	}

	mismatched := host
	mismatched.ServerID = "kaji-mismatch"
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.ConnectHost(mismatched)
	}()
	app.WaitUntil(20*time.Second, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if s.Client() == first || s.ConnGen.GetUntracked() == generation {
		t.Fatal("mismatched ServerID should not reuse the previous client")
	}
}

// Duplicate ConnectHost calls for the same host while a dial is already in flight must not cancel and restart that dial,
// while an explicit Reconnect must still redial.
func TestConnectHostDeduplicatesInFlightDial(t *testing.T) {
	d, _ := startPairingDaemon(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var dials atomic.Int64
	firstArrived := make(chan struct{})
	releaseFirst := make(chan struct{})
	var arrivalOnce sync.Once
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n := dials.Add(1)
			go func(conn net.Conn, attempt int64) {
				defer conn.Close()
				if attempt == 1 {
					arrivalOnce.Do(func() { close(firstArrived) })
					<-releaseFirst
				}
				up, err := net.Dial("tcp", d.Addr())
				if err != nil {
					return
				}
				defer up.Close()
				go func() {
					_, _ = io.Copy(up, conn)
					_ = up.Close()
				}()
				_, _ = io.Copy(conn, up)
			}(c, n)
		}
	}()

	s, app := startPairingPhone(t)
	host := HostEntry{ID: "far", Name: "Build box", URL: "ws://" + ln.Addr().String() + "/ws"}
	go s.ConnectHost(host)

	select {
	case <-firstArrived:
	case <-time.After(10 * time.Second):
		t.Fatal("first dial never reached proxy")
	}

	dupDone := make(chan struct{})
	go func() {
		defer close(dupDone)
		s.ConnectHost(host)
	}()
	select {
	case <-dupDone:
	case <-time.After(2 * time.Second):
		t.Fatal("duplicate ConnectHost did not deduplicate against in-flight dial")
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("duplicate ConnectHost triggered %d dials, want 1", got)
	}

	close(releaseFirst)
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected 1 dial after first connect, got %d", got)
	}

	genBefore := s.ConnGen.GetUntracked()
	app.Post(func() { s.Reconnect() })
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnGen.GetUntracked() > genBefore && s.ConnStatus.GetUntracked() == "connected"
	})
	if got := dials.Load(); got < 2 {
		t.Fatalf("explicit Reconnect triggered %d total dials, want >= 2", got)
	}
}

// Switching between hosts that are known reachable stays calm (no offline/connecting flash and no spurious LostAt),
// and if the target actually goes down during the switch it degrades through silentGrace and regainGrace.
func TestSwitchingToOnlineHostStaysCalmWithoutOfflineFlash(t *testing.T) {
	t.Run("saved hosts", func(t *testing.T) {
		da, _ := startPairingDaemon(t)
		db, _ := startPairingDaemon(t)
		a := HostEntry{ID: "a", Name: "Laptop", URL: da.WSURL()}
		b := HostEntry{ID: "b", Name: "Studio", URL: db.WSURL()}
		s, app := startSavedPhone(t, "a", a, b)
		app.WaitUntil(20*time.Second, func() bool {
			return s.ConnStatus.GetUntracked() == "connected" && s.answers("b")
		})

		var flashed, unreachable, lostSet atomic.Bool
		app.Post(func() {
			s.Scope.Effect(func() {
				if s.ShownStatus() != "connected" {
					flashed.Store(true)
				}
				if s.Unreachable() {
					unreachable.Store(true)
				}
				if !s.LostAt.Get().IsZero() {
					lostSet.Store(true)
				}
			})
		})
		app.Settle()

		go s.ConnectHost(b)
		app.WaitUntil(20*time.Second, func() bool {
			return s.ActiveHostID.GetUntracked() == "b" && s.ConnStatus.GetUntracked() == "connected" && s.answers("a")
		})
		go s.ConnectHost(a)
		app.WaitUntil(20*time.Second, func() bool {
			return s.ActiveHostID.GetUntracked() == "a" && s.ConnStatus.GetUntracked() == "connected"
		})
		app.Settle()

		if flashed.Load() || unreachable.Load() || lostSet.Load() {
			t.Fatalf("online host switch flashed: shown!=connected=%v unreachable=%v lostSet=%v", flashed.Load(), unreachable.Load(), lostSet.Load())
		}
	})

	t.Run("paired entry to linked via host and back", func(t *testing.T) {
		entry, owner := startFleetDaemon(t)
		_, _ = startTalk(t, owner)
		studio, studioOwner := startFleetDaemon(t)
		_, _ = startTalk(t, studioOwner)
		if _, err := owner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Studio", URL: studio.WSURL()}); err != nil {
			t.Fatal(err)
		}
		inv, err := entry.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
		if err != nil {
			t.Fatal(err)
		}
		phone, app := startPairingPhone(t)
		app.Post(func() {
			mountTestPages(phone)
			_ = phone.AddHostFromPairing(inv.Link, "Laptop")
		})
		app.WaitUntil(20*time.Second, func() bool {
			if phone.ConnStatus.GetUntracked() != "connected" {
				return false
			}
			for _, c := range core.Untracked(phone.Scope, phone.linkedHosts) {
				if c.ServerID == studio.ServerID() && c.Status == "online" {
					return true
				}
			}
			return false
		})
		waitForThePhone(t, []*client.Client{studioOwner})

		var flashed, unreachable, lostSet atomic.Bool
		app.Post(func() {
			phone.Scope.Effect(func() {
				if phone.ShownStatus() != "connected" {
					flashed.Store(true)
				}
				if phone.Unreachable() {
					unreachable.Store(true)
				}
				if !phone.LostAt.Get().IsZero() {
					lostSet.Store(true)
				}
			})
		})
		app.Settle()

		app.Post(func() {
			h, ok := phone.connectedHost(studio.ServerID())
			if !ok {
				t.Fatal("linked Studio host not found")
			}
			target := phone.hubHostEntry(h)
			go phone.ConnectHost(target)
		})
		app.WaitUntil(20*time.Second, func() bool {
			return phone.ConnStatus.GetUntracked() == "connected" && phone.ServerInfo.GetUntracked().ServerID == studio.ServerID() && phone.answers(entry.ServerID())
		})

		entryHost := phone.Hosts.GetUntracked()[0]
		go phone.ConnectHost(entryHost)
		app.WaitUntil(20*time.Second, func() bool {
			return phone.ConnStatus.GetUntracked() == "connected" && phone.ServerInfo.GetUntracked().ServerID == entry.ServerID()
		})
		app.Settle()

		if flashed.Load() || unreachable.Load() || lostSet.Load() {
			t.Fatalf("via host switch flashed: shown!=connected=%v unreachable=%v lostSet=%v", flashed.Load(), unreachable.Load(), lostSet.Load())
		}
	})

	t.Run("target drops during switch falls back through silentGrace and regainGrace", func(t *testing.T) {
		da, _ := startPairingDaemon(t)
		db, _ := startPairingDaemon(t)
		proxyB := startSwitchedHost(t)
		proxyB.target.Store(new(db.Addr()))
		a := HostEntry{ID: "a", Name: "Laptop", URL: da.WSURL()}
		b := HostEntry{ID: "b", Name: "Studio", URL: "ws://" + proxyB.addr + "/ws"}
		s, app := startSavedPhone(t, "a", a, b)
		app.WaitUntil(20*time.Second, func() bool {
			return s.ConnStatus.GetUntracked() == "connected" && s.answers("b")
		})

		proxyB.target.Store(nil)
		go s.ConnectHost(b)
		app.WaitUntil(10*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "b" })
		app.Settle()

		if got := core.Untracked(s.Scope, s.ShownStatus); got != "connected" {
			t.Fatalf("right after switching to previously online host: ShownStatus=%q, want connected", got)
		}
		if core.Untracked(s.Scope, s.Unreachable) {
			t.Fatal("right after switching: Unreachable=true, want false")
		}

		app.FastForward(silentGrace)
		if got := core.Untracked(s.Scope, s.ShownStatus); got != "connecting" {
			t.Fatalf("after silentGrace: ShownStatus=%q, want connecting", got)
		}
		if core.Untracked(s.Scope, s.Unreachable) {
			t.Fatal("after silentGrace: Unreachable=true, want false")
		}

		app.FastForward(regainGrace - silentGrace)
		if !core.Untracked(s.Scope, s.Unreachable) {
			t.Fatal("after regainGrace: Unreachable=false, want true")
		}
	})
}

// A session link can name the computer by another entry than the one the app is connected with. Links dial on goroutines of their own.
func TestConnectHostReusesTheSameDaemonOfAnotherEntry(t *testing.T) {
	d, _ := startPairingDaemon(t)
	s, app := startPairingPhone(t)
	app.Post(func() { s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()}) })
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	first := s.Client()
	server := first.ServerInfo().ServerID
	if server == "" {
		t.Fatal("the daemon has no server ID")
	}
	for _, c := range []struct {
		server string
		kept   bool
	}{{server, true}, {"another", false}} {
		asked := make(chan struct{})
		go func() {
			defer close(asked)
			s.ConnectHost(HostEntry{ID: "linked", Name: "Linked", URL: d.WSURL(), ServerID: c.server})
		}()
		app.WaitUntil(20*time.Second, func() bool {
			select {
			case <-asked:
				return true
			default:
				return false
			}
		})
		if kept := s.Client() == first; kept != c.kept {
			t.Fatalf("asked for server %q: the connection was kept = %v, want %v", c.server, kept, c.kept)
		}
	}
}
