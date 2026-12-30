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
