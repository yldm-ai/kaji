//go:build !js

package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every computer of the fleet is listed once, whether the app shows the paired one or another one through it.
func TestComputersListsTheFleetOnce(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	})
	check := func(want ...string) {
		t.Helper()
		var got []string
		for _, h := range core.Untracked(s.Scope, s.Computers) {
			got = append(got, h.Name+" via "+h.Via)
		}
		if !slices.Equal(got, want) {
			t.Errorf("the computers are %q, not %q", got, want)
		}
	}
	app.Post(func() {
		s.Hosts.Set([]HostEntry{{ID: "kaji-laptop", Name: "Laptop", URL: "ws://127.0.0.1:1/ws"}})
		s.ActiveHostID.Set("kaji-laptop")
		s.dialed.Set(s.Hosts.GetUntracked()[0])
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-laptop"})
		s.HubHosts.Set([]protocol.ConnectedHost{
			{ID: "host-1", Name: "Studio", ServerID: "kaji-studio", Status: "online"},
			{ID: "host-2", Name: "Build", ServerID: "kaji-build", Status: "offline"},
			{ID: "host-3", Name: "Off", ServerID: "kaji-off", Disabled: true},
			{ID: "host-4", Name: "Itself", ServerID: "kaji-laptop", Status: "online"},
		})
		check("Laptop via ", "Build via kaji-laptop", "Studio via kaji-laptop")

		// Studio has IDs of its own for the others.
		s.ActiveHostID.Set("host-1")
		s.dialed.Set(HostEntry{ID: "host-1", Name: "Studio", Transport: protocol.SessionTransportVia, Via: "kaji-laptop", ServerID: "kaji-studio"})
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-studio"})
		s.HubHosts.Set([]protocol.ConnectedHost{
			{ID: "host-8", Name: "Laptop", ServerID: "kaji-laptop", Status: "online"},
			{ID: "host-9", Name: "Build", ServerID: "kaji-build", Status: "online"},
		})
		check("Laptop via ", "Build via kaji-laptop", "Studio via kaji-laptop")
	})
	app.Settle()
}

// A saved computer gets the name it has in its fleet once it answers, and keeps one that the user gave it.
func TestAComputerIsNamedAsInItsFleet(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	})
	app.Post(func() {
		s.Hosts.Set([]HostEntry{
			{ID: "address", Name: "100.64.0.7", URL: "ws://100.64.0.7:6767/ws"},
			{ID: "container", Name: "842f574b78da", URL: "ws://100.64.0.8:6767/ws"},
			{ID: "system", Name: "Mac", URL: "ws://100.64.0.9:6767/ws"},
			{ID: "given", Name: "Study", URL: "ws://100.64.0.10:6767/ws"},
		})
		for _, h := range s.Hosts.GetUntracked() {
			s.nameHost(h, protocol.ServerInfoPayload{Name: "mac-studio", Hostname: "Mac"})
		}
		var got []string
		for _, h := range s.Hosts.GetUntracked() {
			got = append(got, h.Name)
		}
		if want := []string{"mac-studio", "mac-studio", "mac-studio", "Study"}; !slices.Equal(got, want) {
			t.Errorf("the computers are called %q, not %q", got, want)
		}
	})
	app.Settle()
}
