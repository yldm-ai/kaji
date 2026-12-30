//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"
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
