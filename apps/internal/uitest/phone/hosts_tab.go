//go:build !js

package phone

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostsLinks are the computers the current one of startHostsTab links to.
type hostsLinks struct{ build, gone string }

// startHostsTab runs a phone on a daemon with two sessions that links to a second one, which is short of memory, and to a third that is gone.
func startHostsTab(t *testing.T, width, height core.Points, options state.BootOptions, stored map[string]string) (*nsgotest.App, *state.AppState, hostsLinks) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	start := func(cpu, load float64, free uint64) *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
			total, free := uint64(32<<30), free<<30
			disks := []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Path: "/", Free: 412 << 30, Total: 1000 << 30}}
			return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, Load1: &load, MemoryTotal: &total, MemoryAvailable: &free, Disks: disks,
				DiskTraffic: &protocol.Traffic{In: 6.3e6, Out: 2.5e6}, NetworkTraffic: &protocol.Traffic{In: 422e3, Out: 268e3}}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	local, build := start(12, 1.2, 20), start(40, 3.5, 1)
	cl := fixture.DialTestDaemon(t, local)
	for _, title := range []string{"Fix the login", "Write the changelog"} {
		if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Run shell verification with permission"}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, url string) string {
		l, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: name, URL: url})
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	links := hostsLinks{build: link("Build Server", build.WSURL()), gone: link("Old Laptop", "ws://127.0.0.1:1/ws")}
	options.DaemonURL, options.SkipFirstRun = local.WSURL(), true
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, options)
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(width, height), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(stored))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:tab-bar") && app.Enabled("id:compose-key")
	})
	return app, st, links
}

// hostSays waits until the label of selector has want, moving the clock to the next readings.
func hostSays(t *testing.T, app *nsgotest.App, selector, want string) {
	t.Helper()
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists(selector) && strings.Contains(app.Find(selector).Props.Label+app.Find(selector).Text, want)
	})
}

// hostReads waits until each of the readings under prefix has a number.
func hostReads(app *nsgotest.App, prefix string, readings ...string) {
	for _, reading := range readings {
		app.WaitUntil(20*time.Second, func() bool {
			app.Advance(time.Second)
			return app.Exists(prefix+reading) && strings.ContainsAny(app.Find(prefix+reading).Props.Label, "0123456789")
		})
	}
}

// MobileHostsTab opens the Hosts tab of a phone whose computer links to two others: the current one stands first with live readings, its page has the last minute and starts a session, and a linked one offers neither a session nor settings.
func MobileHostsTab(t *testing.T) {
	for _, tc := range []struct {
		appearance string
		width      core.Points
	}{{"dark", 390}, {"light", 320}} {
		t.Run(tc.appearance, func(t *testing.T) {
			app, st, links := startHostsTab(t, tc.width, 844, state.BootOptions{InitialAppearance: tc.appearance}, nil)
			current := fixture.ReadState(app, st.ActiveHostID.Get)
			card := func(id string) string { return "id:host-card-" + id }
			shot := func(name string) {
				app.Settle()
				app.Screenshot("hosts-tab/" + name + "-" + tc.appearance)
			}
			fixture.PressMobileTab(app, "tab-hosts")
			fixture.TabSelected(t, app, "tab-hosts")

			// 1. The current computer is first and says so, and the one out of reach is a short card.
			hostSays(t, app, "id:hosts-online", "2 of 3 online")
			hostReads(app, card(current)+"-", "cpu", "memory", "disk")
			hostReads(app, card(links.build)+"-", "cpu", "memory", "disk")
			hostSays(t, app, card(current), "Current host")
			hostSays(t, app, card(current), "2 sessions")
			hostSays(t, app, card(current)+"-disk", "59%, 412 GB free")
			hostSays(t, app, card(links.build), "Linked by")
			hostSays(t, app, card(links.gone), "Offline")
			hostSays(t, app, "id:host-alert-"+links.build+" >> text:Low memory", "Low memory")
			if app.Exists(card(links.gone) + "-cpu") {
				t.Error("a computer out of reach shows a load")
			}
			frame := func(sel string) core.Bounds { return app.Find(sel).WindowFrame() }
			if frame(card(current)).Origin.Y >= frame(card(links.build)).Origin.Y || frame(card(links.gone)).Size.Height >= frame(card(current)).Size.Height {
				t.Errorf("the cards stand at %v, %v and %v", frame(card(current)), frame(card(links.build)), frame(card(links.gone)))
			}
			fits(t, app, tc.width, card(current), card(links.build), card(links.gone), "id:tab-bar >> id:tab-hosts")
			shot("list")
			app.ScrollIntoView("id:hosts-tab-add")
			fits(t, app, tc.width, "id:hosts-tab-add")
			app.PullToRefresh("id:hosts-list")
			app.ScrollTo("id:hosts-list", core.Point{})
			app.Settle()

			// 2. Its page has the readings large, and the session starts on it.
			app.Press(card(current))
			app.WaitFor("id:host-page", 3*time.Second)
			hostSays(t, app, "id:host-status", "")
			hostReads(app, "id:host-chart-", "cpu", "memory", "load", "network")
			for range 3 {
				app.Advance(time.Second)
				app.Settle()
			}
			fits(t, app, tc.width, "id:host-start", "id:host-settings", "id:btn-mobile-back")
			for _, sel := range []string{"id:host-reconnect", "id:host-gone"} {
				if app.Exists(sel) {
					t.Errorf("the page of the current computer has %s", sel)
				}
			}
			shot("page")
			hostSays(t, app, "id:host-disk-home", "412 GB free · 588 GB of 1000 GB")
			app.WaitFor("id:host-disk-traffic", 3*time.Second)
			hostSays(t, app, "id:host-sessions", "Sessions, 2")
			app.ScrollIntoView("id:host-terminals")
			shot("page-work")
			// The numbers of its tasks come with an answer of their own.
			app.WaitUntil(20*time.Second, func() bool {
				app.Advance(time.Second)
				return len(app.QueryMounted("id:host-tasks-queued")) == 1
			})
			app.ScrollIntoView("id:host-tasks-queued")
			hostSays(t, app, "id:host-tasks-running", "of 8 sessions")
			shot("page-tasks")
			app.ScrollTo("id:host-page-list", core.Point{})
			app.Settle()
			app.Press("id:host-start")
			app.WaitUntil(5*time.Second, func() bool { return fixture.ReadState(app, navigation.Of(st.Shell).ComposeOpen.Get) })
			app.Settle()
			app.Back()
			app.WaitUntil(5*time.Second, func() bool { return !fixture.ReadState(app, navigation.Of(st.Shell).ComposeOpen.Get) })

			// 3. The gear opens how it is connected, and back leads through the page to the tab.
			app.Press("id:host-settings")
			app.WaitForGone("id:host-page >> id:host-start", 5*time.Second)
			app.Back()
			app.WaitFor("id:host-start", 5*time.Second)
			app.Back()
			app.WaitFor("id:tab-bar", 5*time.Second)
			fixture.TabSelected(t, app, "tab-hosts")

			// 4. Work starts on a linked computer too. It has no settings, as it is not paired.
			app.Press(card(links.build))
			app.WaitFor("id:host-page", 3*time.Second)
			hostReads(app, "id:host-chart-", "cpu", "memory", "load", "network")
			if app.Exists("id:host-settings") {
				t.Error("the page of a linked computer has settings")
			}
			if !app.Exists("id:host-start") {
				t.Error("the page of a linked computer does not start work on it")
			}
			shot("linked")
			app.Back()
			app.WaitFor("id:tab-bar", 5*time.Second)
			app.Press(card(links.gone))
			app.WaitFor("id:host-page", 3*time.Second)
			if app.Exists("id:host-chart-cpu") {
				t.Error("the page of a computer out of reach shows a load")
			}
			shot("offline")
		})
	}
}

// MobileHostSwitch starts work on another paired computer from its page, which goes there as it has no project yet, and tells of one that is removed while its page shows.
func MobileHostSwitch(t *testing.T) {
	app, st, _ := startHostsTab(t, 390, 844, state.BootOptions{}, nil)
	studio, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { studio.Close() })
	pair := func(hosts ...state.HostEntry) {
		app.Post(func() {
			st.Hosts.Set(append(append([]state.HostEntry(nil), st.Hosts.GetUntracked()...), hosts...))
			st.SyncBackgroundHosts()
		})
		app.Settle()
	}
	pair(state.HostEntry{ID: "studio", Name: "Studio", URL: studio.WSURL()}, state.HostEntry{ID: "attic", Name: "Attic", URL: "ws://127.0.0.1:1/ws"})
	fixture.PressMobileTab(app, "tab-hosts")
	app.WaitFor("id:host-card-attic", 5*time.Second)
	app.ScrollIntoView("id:host-card-attic")
	app.Press("id:host-card-attic")
	app.WaitFor("id:host-settings", 5*time.Second)
	app.Settle()
	app.Screenshot("hosts-tab/other")
	app.Post(func() {
		hosts := st.Hosts.GetUntracked()
		st.Hosts.Set(append([]state.HostEntry(nil), hosts[:len(hosts)-1]...))
	})
	app.WaitFor("id:host-gone", 5*time.Second)
	app.Screenshot("hosts-tab/gone")
	app.Back()
	app.WaitFor("id:tab-bar", 5*time.Second)

	app.ScrollIntoView("id:host-card-studio")
	app.Press("id:host-card-studio")
	app.WaitUntil(20*time.Second, func() bool { app.Advance(time.Second); return app.Exists("id:host-start") })
	app.Press("id:host-start")
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return fixture.ReadState(app, func() bool { return st.ActiveHostID.Get() == "studio" && st.ConnStatus.Get() == "connected" })
	})
}

// MobileFleetFromHeader looks at the fleet of a phone that is paired with one computer from the top of its first page, there and while the app shows another computer.
func MobileFleetFromHeader(t *testing.T) {
	app, st, links := startHostsTab(t, 390, 844, state.BootOptions{}, nil)
	connected := func(id string) {
		t.Helper()
		app.WaitUntil(20*time.Second, func() bool {
			app.Advance(time.Second)
			return fixture.ReadState(app, func() bool { return st.ActiveHostID.Get() == id && st.ConnStatus.Get() == "connected" })
		})
		app.Settle()
	}
	home := fixture.ReadState(app, st.ActiveHostID.Get)
	connected(home)
	// A header this narrow has room for the number alone.
	app.WaitFor("id:home-host >> text:2", 10*time.Second)
	app.Screenshot("fleet-header/header")
	app.Press("id:home-host")
	app.WaitFor("id:host-card-"+links.build, 5*time.Second)
	app.Settle()

	// Work on it brings the app there.
	app.Post(func() {
		for _, h := range st.Computers() {
			if h.ID == links.build {
				hostview.Connect(st, h)
			}
		}
	})
	connected(links.build)
	app.Resize(320, 700)
	app.Settle()
	fixture.PressMobileTab(app, "tab-control")
	// Computers at a loopback address are not shared in a fleet, but the paired one leads to them all.
	app.WaitFor("id:home-host >> text:2", 5*time.Second)
	host, settings := app.Find("id:home-host").WindowFrame(), app.Find("id:open-settings").WindowFrame()
	if host.Origin.X < 0 || host.Origin.X+host.Size.Width > settings.Origin.X {
		t.Errorf("the computers at %+v run into the settings at %+v", host, settings)
	}
	app.Screenshot("fleet-header/narrow")
}
