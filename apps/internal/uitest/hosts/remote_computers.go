//go:build !js

package hosts

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// noScreen is a server without a screen.
type noScreen struct{ fakeHostScreen }

func (*noScreen) Supported() (bool, string) { return false, "no display" }

// RemoteDesktopPicksComputer is a phone paired with one computer of a fleet: the remote desktop lists the screens of all, shows the one that is tapped and goes on to another, and its input goes to the computer whose screen shows.
func RemoteDesktopPicksComputer(t *testing.T) {
	laptop, studio, bench := &fakeHostScreen{}, &fakeHostScreen{}, &fakeHostScreen{}
	ui, d, app := startAppOnScreen(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844, laptop)
	turnOn := func(d *server.Daemon) {
		t.Helper()
		cl := fixture.DialTestDaemon(t, d)
		cfg, err := cl.GetDaemonConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		cfg.RemoteDesktop = true
		if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	turnOn(d)
	owner := fixture.DialTestDaemon(t, d)
	// servers are the IDs of the computers in every list, and links those that the paired one gives them.
	servers, links := map[string]string{"Laptop": d.ServerID()}, map[string]string{}
	link := func(name, url string) {
		t.Helper()
		h, err := owner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: url})
		if err != nil {
			t.Fatal(err)
		}
		links[name] = h.ID
	}
	start := func(name string, screen remotedesktop.Backend) *server.Daemon {
		t.Helper()
		other, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { other.Close() })
		link(name, other.WSURL())
		servers[name] = other.ServerID()
		return other
	}
	turnOn(start("Studio", studio))
	setRemoteDesktop(t, start("Workshop", bench), false)
	start("Server", &noScreen{})
	link("Old laptop", "ws://127.0.0.1:1/ws")

	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !fixture.ReadState(ui, ok) {
			if time.Now().After(deadline) {
				t.Fatalf("%s; the list is %+v, phase %q, %q", what, fixture.ReadState(ui, app.RemoteDesktop.Computers.List), fixture.ReadState(ui, app.RemoteDesktop.Phase.Get), fixture.ReadState(ui, app.RemoteDesktop.EndReason.Get))
			}
			ui.Advance(time.Second)
			time.Sleep(20 * time.Millisecond)
		}
	}
	wait("the fleet is not known", func() bool { return len(app.Computers()) == 5 })
	home := fixture.ReadState(ui, app.ActiveHostID.Get)

	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-computers", 5*time.Second)
	wait("not every computer said what it has", func() bool {
		states := map[string]state.RemoteComputerState{}
		for _, c := range app.RemoteDesktop.Computers.List() {
			states[c.Host.ID] = c.State
			if c.Connectable() && c.OS == "" {
				return false
			}
		}
		return states[home] == state.RemoteComputerReady && states[links["Studio"]] == state.RemoteComputerReady && states[links["Workshop"]] == state.RemoteComputerOff &&
			states[links["Server"]] == state.RemoteComputerNoScreen && states[links["Old laptop"]] == state.RemoteComputerOffline
	})
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-computers-phone")
	for _, name := range []string{"Laptop", "Studio", "Workshop", "Server"} {
		if !ui.Exists("id:remote-computer-" + servers[name]) {
			t.Errorf("%s is not listed", name)
		}
	}
	// A server in reach is not taken for one that is away, and stands below those with a screen.
	ui.WaitFor("text:Online, no screen or simulator", time.Second)
	if server, workshop := ui.Find("id:remote-computer-"+servers["Server"]).WindowFrame(), ui.Find("id:remote-computer-"+servers["Workshop"]).WindowFrame(); server.Origin.Y <= workshop.Origin.Y {
		t.Errorf("the server stands at %+v, above the computer at %+v", server, workshop)
	}
	ui.WaitFor("text:Offline: Old laptop", time.Second)

	// live waits for the picture of the computer name and types on it, which only that one's screen may take.
	typed := 0
	live := func(name string, screen, other *fakeHostScreen) {
		t.Helper()
		wait("the screen does not show", func() bool {
			return app.ServerInfo.Get().ServerID == servers[name] && app.RemoteDesktop.Phase.Get() == state.RemoteDesktopLive && app.RemoteDesktop.FrameSize.Get().Width > 0
		})
		ui.WaitFor("id:remote-desktop-frame", 5*time.Second)
		typed++
		word := "word" + strings.Repeat("!", typed)
		ui.Post(func() {
			app.RemoteDesktop.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: word})
		})
		screen.waitInput(t, ui, "type "+word)
		for _, in := range other.all() {
			if in == "type "+word {
				t.Errorf("another computer got %q", in)
			}
		}
	}
	ui.Press("id:remote-computer-" + servers["Studio"])
	live("Studio", studio, laptop)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-computers-live")

	open := func() {
		t.Helper()
		ui.WaitFor("id:remote-desktop-computers", 5*time.Second)
		ui.Press("id:remote-desktop-computers")
		// The computers are linked to the paired one alone, which leads to them from everywhere.
		wait("not every screen is offered", func() bool {
			n := 0
			for _, c := range app.RemoteDesktop.Computers.List() {
				if c.Connectable() && c.State != state.RemoteComputerChecking {
					n++
				}
			}
			return n == 4
		})
		ui.Settle()
	}
	// One with remote control off says so and is turned on from here.
	open()
	shotBothThemes(t, ui, app, ui, "remote-desktop-computers-menu")
	ui.Press("id:remote-computer-" + servers["Workshop"])
	wait("the switch is not offered", func() bool {
		st := app.RemoteDesktop.Status.Get()
		return app.ServerInfo.Get().ServerID == servers["Workshop"] && st != nil && !st.Enabled && app.RemoteDesktop.Phase.Get() == state.RemoteDesktopEnded
	})
	ui.Press("id:remote-desktop-enable")
	live("Workshop", bench, studio)

	open()
	ui.Press("id:remote-computer-" + servers["Laptop"])
	live("Laptop", laptop, bench)

	// The name has room between the button that closes the view and the menus.
	// It opens the menu once the computer the app went back to has listed the others.
	ui.WaitFor("id:remote-desktop-computers", 5*time.Second)
	ui.Settle()
	name, first := ui.Find("id:remote-desktop-computers").WindowFrame(), ui.Find("id:remote-desktop-close").WindowFrame()
	if name.Origin.X < first.Origin.X+first.Size.Width || name.Size.Width < 100 || name.Origin.X+name.Size.Width > 390 {
		t.Errorf("the name stands at %+v beside the button at %+v", name, first)
	}

	// One that does not answer says why, leaves the others alone and is no dead end.
	ui.Post(func() {
		app.RemoteDesktop.Computers.Choose(state.HostEntry{ID: "gone", ServerID: "gone", Name: "Gone", Transport: protocol.SessionTransportVia, Via: home})
	})
	wait("nothing says why there is no screen", func() bool {
		return app.RemoteDesktop.Phase.Get() == state.RemoteDesktopEnded && app.RemoteDesktop.EndReason.Get() != ""
	})
	ui.WaitFor("id:remote-desktop-retry", 5*time.Second)
	ui.Press("id:remote-desktop-computers")
	wait("the paired computer is not offered", func() bool {
		for _, c := range app.RemoteDesktop.Computers.List() {
			if c.Host.ID == home && c.State == state.RemoteComputerReady {
				return true
			}
		}
		return false
	})
	ui.Settle()
	ui.Press("id:remote-computer-" + servers["Laptop"])
	live("Laptop", laptop, bench)

	ui.Press("id:remote-desktop-close")
	ui.WaitForGone("id:remote-desktop", 5*time.Second)
}

// RemoteDesktopTellsComputersApart is a fleet with two computers of one name: the list gives the address of each, and that of no other.
func RemoteDesktopTellsComputersApart(t *testing.T) {
	ui, d, app := startAppOnScreen(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844, &fakeHostScreen{})
	owner := fixture.DialTestDaemon(t, d)
	addresses := map[string]string{}
	for range 2 {
		other, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeHostScreen{}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { other.Close() })
		if _, err := owner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Studio", URL: other.WSURL()}); err != nil {
			t.Fatal(err)
		}
		address, _, _ := state.URLHost(other.WSURL())
		addresses[other.ServerID()] = address
	}
	ui.WaitUntil(30*time.Second, func() bool { return len(app.Computers()) == 3 })
	ui.Post(app.RemoteDesktop.Show)
	for id, address := range addresses {
		ui.WaitFor("id:remote-computer-"+id, 30*time.Second)
		if label := ui.Find("id:remote-computer-" + id).Props.Label; !strings.HasPrefix(label, "Studio, "+address+" · ") {
			t.Errorf("the computer at %s is called %q", address, label)
		}
	}
	if label := ui.Find("id:remote-computer-" + d.ServerID()).Props.Label; strings.Contains(label, "127.0.0.1") {
		t.Errorf("the only computer of its name is called %q", label)
	}
}

// RemoteDesktopRefusesDevice is a device that may not manage the computer: the view says so for its screen and its simulators, and offers nothing that the computer would refuse.
func RemoteDesktopRefusesDevice(t *testing.T) {
	ui, d, app := startAppOnScreen(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844, &fakeHostScreen{})
	setRemoteDesktop(t, d, false)
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	permissions, err := protocol.PresetPermissions(protocol.PresetOperator)
	if err != nil {
		t.Fatal(err)
	}
	ui.Post(func() {
		info := app.ServerInfo.GetUntracked()
		info.Access = &protocol.SessionAccess{Permissions: permissions}
		app.ServerInfo.Set(info)
	})
	for _, show := range []func(){app.RemoteDesktop.Show, app.RemoteDesktop.ShowSimulators} {
		ui.Post(show)
		ui.WaitFor("text:This device may not control this computer", 10*time.Second)
		ui.WaitFor("text:make this device an owner", 5*time.Second)
		for _, id := range []string{"id:remote-desktop-enable", "id:remote-desktop-grant", "id:remote-simulator-list"} {
			if ui.Exists(id) {
				t.Errorf("%s is offered", id)
			}
		}
		ui.Post(app.RemoteDesktop.Close)
		ui.WaitForGone("id:remote-desktop-notice", 5*time.Second)
	}
}
