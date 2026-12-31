package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadableHostName(t *testing.T) {
	for _, c := range []struct{ name, address, want string }{
		{"Study", "ws://192.168.1.5:6767/ws", "Study"},
		{"842f574b78da", "ws://192.168.1.5:6767/ws", "192.168.1.5"},
		{"", "ws://100.64.0.7:6767/relay/ws", "100.64.0.7"},
		{"842f574b78da", "", "842f574b78da"},
		{"cafe-mac-mini", "ws://192.168.1.5:6767/ws", "cafe-mac-mini"},
	} {
		if got := ReadableHostName(c.name, c.address); got != c.want {
			t.Errorf("ReadableHostName(%q, %q) = %q, want %q", c.name, c.address, got, c.want)
		}
	}
}

func TestActiveAndRemoteHostNamesAvoidContainerIDs(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	s.Hosts.Set([]HostEntry{
		{ID: "h-active", Name: "842f574b78da", URL: "ws://macbook-pro.local:6767/ws"},
		{ID: "h-remote", Name: "842f574b78da", URL: "ws://build-box.local:6767/ws"},
	})
	s.ActiveHostID.Set("h-active")
	if got := core.Untracked(cx, s.ActiveHostName); got != "macbook-pro.local" {
		t.Fatalf("ActiveHostName() = %q, want macbook-pro.local", got)
	}
	next, _ := syncHubHosts(nil, []linkedHost{{ConnectedHost: protocol.ConnectedHost{ID: "h-hub", Name: "842f574b78da", URL: "ws://macbook-pro.local:6767/ws", Status: "online", ServerID: "srv-mbp"}}}, "srv-self", time.Now())
	if got := next["h-hub"].Name; got != "macbook-pro.local" {
		t.Fatalf("syncHubHosts Name = %q, want macbook-pro.local", got)
	}
	s.RemoteSessions.Set(map[string]RemoteHost{
		"h-remote": {ID: "h-remote", Name: "842f574b78da", ServerID: "srv-remote", Status: RemoteOnline},
	})
	if got := core.Untracked(cx, func() string { return s.RemoteHostName("h-remote") }); got != "build-box.local" {
		t.Fatalf("RemoteHostName(h-remote) = %q, want build-box.local", got)
	}
}

func TestServerName(t *testing.T) {
	for _, c := range []struct{ fleet, system, want string }{
		{"mac-studio", "Mac", "mac-studio"},
		{"macbook-air", "842f574b78da", "macbook-air"},
		{"", "blackmac.local", "blackmac.local"},
		{"100.64.0.7", "blackmac", "blackmac"},
		{"", "842f574b78da", ""},
	} {
		if got := ServerName(protocol.ServerInfoPayload{Name: c.fleet, Hostname: c.system}); got != c.want {
			t.Errorf("ServerName(%q, %q) = %q, want %q", c.fleet, c.system, got, c.want)
		}
	}
}

// A name that somebody typed stays; what the pairing took from the computer gives way to the name in the fleet.
func TestGivenName(t *testing.T) {
	info := protocol.ServerInfoPayload{Name: "mac-studio", Hostname: "Mac"}
	for name, want := range map[string]bool{"Study": true, "mac-studio": true, "": false, "100.64.0.7": false, "842f574b78da": false, "Mac": false, "mac": false} {
		if got := givenName(name, info); got != want {
			t.Errorf("givenName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestRenamedComputerIsCalledSoInItsWork renames a computer whose work is listed, and has that work change over the connection from before.
func TestRenamedComputerIsCalledSoInItsWork(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	})
	before := HostEntry{ID: "studio", Name: "mac.local", URL: "ws://192.168.1.20:6767/ws"}
	names := func(when string, want int) {
		app.Settle()
		s.Scope.Untrack(func() {
			work := s.RemoteWorkspaces.Get()
			if len(work) != want {
				t.Fatalf("%s: %d workspaces are listed, want %d", when, len(work), want)
			}
			for _, w := range work {
				if w.HostName != "Studio" {
					t.Errorf("%s: %s is on %q", when, w.Workspace.ID, w.HostName)
				}
			}
			if got := s.RemoteSessions.Get()["studio"].Name; got != "Studio" {
				t.Errorf("%s: the sessions are on %q", when, got)
			}
		})
	}
	app.Post(func() {
		s.Hosts.Set([]HostEntry{before})
		s.setSavedRemoteHost(RemoteHost{ID: "studio", Name: before.Name}, nil, nil)
		s.setHostWorkspaces("studio", before, []protocol.Workspace{{ID: "a"}})
		s.RenameHost("studio", "Studio")
	})
	names("after the new name", 1)
	app.Post(func() { s.upsertHostWorkspace(s.asSaved(before), protocol.Workspace{ID: "b"}) })
	names("after an update", 2)
}
