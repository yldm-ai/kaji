//go:build !js

package hosts

import (
	"context"
	"errors"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeSimulatorHost has a phone that is off and a tablet that somebody else started. Running ones are attached devices with the screen of fakePhone.
type fakeSimulatorHost struct {
	screen fakePhone

	mu    sync.Mutex
	list  []protocol.RemoteSimulator
	calls []string
}

func (f *fakeSimulatorHost) Displays() []protocol.RemoteDisplay {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []protocol.RemoteDisplay
	for _, sim := range f.list {
		if sim.State == protocol.RemoteSimulatorOn {
			out = append(out, protocol.RemoteDisplay{ID: sim.DisplayID, Width: 540, Height: 1170, Scale: 1, Name: sim.Name, Buttons: []string{protocol.RemoteDeviceHome, protocol.RemoteDevicePower, protocol.RemoteDeviceVolumeUp, protocol.RemoteDeviceVolumeDown, protocol.RemoteDeviceTurn, protocol.RemoteDeviceShake}})
		}
	}
	return out
}

func (f *fakeSimulatorHost) Screen(int) remotedesktop.DeviceScreen { return &f.screen }

// List ends what was under way at the look before.
func (f *fakeSimulatorHost) List(context.Context) []protocol.RemoteSimulator {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.list)
	for i := range f.list {
		sim := &f.list[i]
		switch sim.State {
		case protocol.RemoteSimulatorStarting:
			sim.State, sim.Started, sim.DisplayID = protocol.RemoteSimulatorOn, true, protocol.FirstDeviceDisplayID+1+i
		case protocol.RemoteSimulatorStopping:
			sim.State, sim.Started, sim.DisplayID = protocol.RemoteSimulatorOff, false, 0
		}
	}
	return out
}

func (f *fakeSimulatorHost) Set(_ context.Context, req protocol.RemoteSimulatorSetRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.list, func(sim protocol.RemoteSimulator) bool { return sim.ID == req.ID })
	switch {
	case i < 0:
		return errors.New("not installed")
	case req.On:
		f.calls = append(f.calls, "start "+req.ID)
		f.list[i].State = protocol.RemoteSimulatorStarting
	case !f.list[i].Started && !req.Foreign:
		return errors.New("somebody else's")
	default:
		f.calls = append(f.calls, "stop "+req.ID)
		f.list[i].State = protocol.RemoteSimulatorStopping
	}
	return nil
}

func (f *fakeSimulatorHost) told() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// RemoteDesktopStartsSimulators starts a simulator of the host from the remote view, sees it and shuts it down, and asks first for one that Kaji did not start.
func RemoteDesktopStartsSimulators(t *testing.T) {
	sims := &fakeSimulatorHost{list: []protocol.RemoteSimulator{
		{ID: "ios:P", Name: "iPhone 18 Pro", System: "iOS 27.0", State: protocol.RemoteSimulatorOff},
		{ID: "ios:T", Name: "iPad Air", System: "iOS 27.0", State: protocol.RemoteSimulatorOn, DisplayID: protocol.FirstDeviceDisplayID},
		{ID: "avd:Pixel_9", Name: "Pixel 9", System: "Android API 36", State: protocol.RemoteSimulatorOff},
		{ID: "tinydroid:default", Name: "Tinydroid", System: "Android 11 (API 30)", State: protocol.RemoteSimulatorUnsupported, Reason: "Tinydroid is not supported on macOS; it requires a Linux x86-64 host."},
	}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeHostScreen{}, RemoteDesktopDevices: sims, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, app)
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	until := func(cond func() bool) {
		t.Helper()
		var ok atomic.Bool
		ui.WaitUntil(10*time.Second, func() bool {
			// The app looks at a starting simulator again after two seconds, and in a window the clock only moves when the test moves it.
			ui.Advance(100 * time.Millisecond)
			ui.Post(func() { ok.Store(cond()) })
			return ok.Load()
		})
	}
	shows := func(phone bool) func() bool {
		return func() bool {
			size := app.RemoteDesktop.FrameSize.GetUntracked()
			return size.Width > 0 && (size.Height > size.Width) == phone
		}
	}
	until(func() bool { return app.RemoteDesktop.Supported() })
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	ui.WaitFor("id:remote-desktop-simulators", 5*time.Second)
	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-ios-P", 5*time.Second)
	ui.WaitFor("id:remote-simulator-ios-T-off", 5*time.Second)
	ui.WaitFor("id:remote-simulator-tinydroid-default-reason", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/menu")
	ui.Press("id:remote-simulator-ios-P")
	until(shows(true))
	ui.WaitFor("id:remote-desktop-frame", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/shown")

	ui.Press("id:remote-desktop-device")
	ui.WaitFor("id:remote-device-turn", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/device")
	if ui.Exists("id:remote-device-back") || ui.Exists("id:remote-device-recents") {
		t.Fatal("offers Android's buttons on an iPhone")
	}
	for _, button := range []string{protocol.RemoteDeviceTurn, protocol.RemoteDeviceShake} {
		ui.Press("id:remote-device-" + button)
		ui.WaitUntil(5*time.Second, func() bool { return sims.screen.got("press " + button) })
	}
	if fixture.Headless() {
		saved := filepath.Join(t.TempDir(), "phone.png")
		ui.SaveFile = func(nsgotest.FileSave) string { return saved }
		ui.Press("id:remote-device-shot")
		ui.WaitUntil(10*time.Second, func() bool {
			f, err := os.Open(saved)
			if err != nil {
				return false
			}
			defer f.Close()
			c, err := png.DecodeConfig(f)
			return err == nil && c.Width == 540 && c.Height == 1170
		})
		if name := ui.Saves[0].Name; !strings.HasPrefix(name, "iPhone 18 Pro ") || !strings.HasSuffix(name, ".png") {
			t.Fatalf("the picture is called %q", name)
		}
	} else {
		ui.Key("escape")
	}
	ui.WaitForGone("id:remote-device-shot", 5*time.Second)

	// The log of the device shown before does not stay under the error of this one.
	ui.Post(func() {
		app.RemoteDesktop.LogcatOutput.Set("I Demo: from another device")
		app.RemoteDesktop.OpenLogcat()
	})
	ui.WaitFor("id:remote-device-logcat-error", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/logcat")
	if ui.Exists("text:I Demo: from another device") {
		t.Fatal("shows the log of another device")
	}
	ui.Press("id:remote-device-logcat-close")
	ui.WaitForGone("id:remote-device-logcat-close", 5*time.Second)

	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-ios-P-off", 5*time.Second)
	ui.Press("id:remote-simulator-ios-P-off")
	until(shows(false))
	if got := sims.told(); !slices.Equal(got, []string{"start ios:P", "stop ios:P"}) {
		t.Fatalf("the host was told %q", got)
	}

	ui.WaitForGone("id:remote-simulator-ios-T", 5*time.Second)
	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-ios-T-off", 5*time.Second)
	ui.Press("id:remote-simulator-ios-T-off")
	ui.WaitFor("id:remote-simulator-foreign-go", 5*time.Second)
	ui.Settle()
	ui.Screenshot("simulators/foreign")
	if got := sims.told(); len(got) != 2 {
		t.Fatalf("shut down before it was confirmed: %q", got)
	}
	ui.Press("id:remote-simulator-foreign-go")
	ui.WaitUntil(5*time.Second, func() bool { return slices.Contains(sims.told(), "stop ios:T") })
}

// TinydroidPageOpensWhereItRuns shows the addresses of Tinydroid's own page and of its adb, which are local to the daemon's computer, only when that is this one. An adb address that other computers reach shows on all of them.
func TinydroidPageOpensWhereItRuns(t *testing.T) {
	const page = "http://127.0.0.1:8099/"
	sims := &fakeSimulatorHost{list: []protocol.RemoteSimulator{
		{ID: "tinydroid:default", Name: "Tinydroid", System: "Android 11 (API 30)", State: protocol.RemoteSimulatorOn, DisplayID: protocol.FirstDeviceDisplayID, WebURL: page, ADBAddr: "127.0.0.1:5555"},
		{ID: "avd:Pixel_9", Name: "Pixel 9", System: "Android API 36", State: protocol.RemoteSimulatorOn, DisplayID: protocol.FirstDeviceDisplayID + 1, ADBAddr: "192.0.2.7:5555"},
	}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeHostScreen{}, RemoteDesktopDevices: sims, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		local string
		here  bool
	}{
		{"this computer", d.WSURL(), true},
		{"another computer", fixture.StartTestDaemon(t).WSURL(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
			var app *state.AppState
			ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				app = state.NewAppState(cx, state.BootOptions{DaemonURL: c.local, SkipFirstRun: true})
				return fixture.RootOf(cx, app)
			}, nsgotest.Size(1280, 820), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
			until := func(cond func() bool) {
				t.Helper()
				var ok atomic.Bool
				ui.WaitUntil(10*time.Second, func() bool {
					ui.Post(func() { ok.Store(cond()) })
					return ok.Load()
				})
			}
			until(app.RemoteDesktop.Connected)
			if !c.here {
				go app.ConnectHost(state.HostEntry{ID: "studio", Name: "Studio", URL: d.WSURL()})
				until(func() bool { return app.ActiveHostID.GetUntracked() == "studio" && app.RemoteDesktop.Connected() })
			}
			until(app.RemoteDesktop.Supported)
			ui.Post(app.RemoteDesktop.Show)
			ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
			ui.WaitFor("id:remote-desktop-simulators", 5*time.Second)
			ui.Press("id:remote-desktop-simulators")
			ui.WaitFor("id:remote-simulator-avd-Pixel_9-detail >> text:ADB 192.0.2.7:5555", 5*time.Second)
			const detail = "id:remote-simulator-tinydroid-default-detail"
			if ui.Exists(detail+" >> text:"+page) != c.here || ui.Exists(detail+" >> text:ADB 127.0.0.1:5555") != c.here {
				t.Error("the list of simulators has the wrong address")
			}
			if ui.Exists(detail) != c.here {
				t.Error("the line of the addresses is there without one, or missing")
			}
			ui.Press("id:remote-simulator-tinydroid-default")
			ui.WaitFor("id:remote-desktop-device", 10*time.Second)
			ui.Press("id:remote-desktop-device")
			ui.WaitFor("id:remote-device-shot", 5*time.Second)
			if ui.Exists("id:remote-device-web-url") != c.here {
				t.Error("the menu of the device offers the wrong address")
			}
			ui.Key("escape")
			ui.WaitForGone("id:remote-device-shot", 5*time.Second)

			ui.Post(func() {
				app.RemoteDesktop.Close()
				app.OpenSetting("general.remote-desktop")
			})
			ui.WaitFor("id:settings-tinydroid-status >> text:Running", 5*time.Second)
			if ui.Exists("id:settings-tinydroid >> text:"+page) != c.here {
				t.Error("the settings have the wrong address")
			}
		})
	}
}

// PhoneReachesTinydroidOnLinux starts the Linux host's Tinydroid from the phone remote view,
// sends a tap to its screen, and shuts it down again. The screenshots cover the Liquid Glass
// simulator picker and the live device view.
func PhoneReachesTinydroidOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon of the test is the host, and only Linux has Tinydroid")
	}
	sims := &fakeSimulatorHost{list: []protocol.RemoteSimulator{
		{ID: "tinydroid:default", Name: "Tinydroid", System: "Android 11 (API 30)", State: protocol.RemoteSimulatorUnsupported, ReasonCode: protocol.RemoteSimulatorNoProgram},
	}}
	screen := &fakeHostScreen{}
	d, err := server.Start(server.Options{
		HomeDir:              t.TempDir(),
		ListenAddr:           "127.0.0.1:0",
		RemoteDesktopBackend: screen,
		RemoteDesktopDevices: sims,
		RemoteSimulators:     sims,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	setRemoteDesktop(t, d, false)
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, app)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))

	ui.WaitUntil(10*time.Second, func() bool {
		return app.Client() != nil && app.Client().ServerInfo().OS == "linux"
	})
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-simulators", 5*time.Second)
	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulators-empty", 5*time.Second)
	ui.WaitFor("id:remote-simulators-enable", 5*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "tinydroid-phone/empty")
	ui.Press("id:remote-simulators-enable")
	ui.WaitUntil(5*time.Second, func() bool { return d.Config().RemoteDesktop })
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	// The menu stays open and lists what the host has now.
	ui.WaitFor("id:remote-simulator-tinydroid-default-install", 5*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "tinydroid-phone/install")

	// Installed on the host, it is there to start the next time the menu opens.
	sims.mu.Lock()
	sims.list[0].State, sims.list[0].ReasonCode = protocol.RemoteSimulatorOff, ""
	sims.mu.Unlock()
	ui.Key("escape")
	ui.WaitForGone("id:remote-simulator-tinydroid-default", 5*time.Second)
	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-tinydroid-default", 5*time.Second)
	ui.WaitForGone("id:remote-simulator-tinydroid-default-install", 5*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "tinydroid-phone/menu")

	ui.Press("id:remote-simulator-tinydroid-default")
	ui.WaitUntil(10*time.Second, func() bool {
		s := app.RemoteDesktop.FrameSize.GetUntracked()
		return s.Height > s.Width
	})
	ui.WaitFor("id:remote-desktop-frame", 5*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "tinydroid-phone/live")

	if len(ui.QueryMounted("id:remote-desktop-screen")) == 0 {
		t.Fatal("Tinydroid did not reach the phone screen surface")
	}
	ui.PressAt("id:remote-desktop-screen", centerOf(ui, "id:remote-desktop-screen"))
	// The tap is Tinydroid's: it reaches the device, not the computer's screen.
	ui.WaitUntil(5*time.Second, func() bool {
		sims.screen.mu.Lock()
		defer sims.screen.mu.Unlock()
		return slices.ContainsFunc(sims.screen.input, func(in string) bool { return strings.HasPrefix(in, "click ") })
	})

	ui.Press("id:remote-desktop-simulators")
	ui.WaitFor("id:remote-simulator-tinydroid-default-off", 5*time.Second)
	ui.Press("id:remote-simulator-tinydroid-default-off")
	ui.WaitUntil(10*time.Second, func() bool {
		for _, sim := range sims.List(t.Context()) {
			return sim.State == protocol.RemoteSimulatorOff
		}
		return false
	})
	if got := sims.told(); !slices.Equal(got, []string{"start tinydroid:default", "stop tinydroid:default"}) {
		t.Fatalf("the Linux host was told %q", got)
	}
}

// PhoneOpensSimulatorsFromSettings finds Tinydroid by name: Settings has a row for the simulators, which lists those of a server that has no screen of its own, and a press starts one and shows it.
func PhoneOpensSimulatorsFromSettings(t *testing.T) {
	sims := &fakeSimulatorHost{list: []protocol.RemoteSimulator{
		{ID: "tinydroid:default", Name: "Tinydroid", System: "Android 11 (API 30)", State: protocol.RemoteSimulatorUnsupported, ReasonCode: protocol.RemoteSimulatorNoProgram},
	}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &noScreen{}, RemoteDesktopDevices: sims, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = false
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, app)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	fixture.PressMobileTab(ui, "tab-settings")
	ui.WaitFor("id:more-surface", 5*time.Second)
	ui.Press("id:more-simulators")

	// Off on the host: the page says so and turns it on in place, which lists the simulators.
	ui.WaitFor("id:remote-desktop-enable", 10*time.Second)
	ui.Press("id:remote-desktop-enable")
	row := "id:remote-simulator-row-tinydroid-default"
	ui.WaitFor(row+"-install", 10*time.Second)

	// Installed on the host, it is there to start.
	sims.mu.Lock()
	sims.list[0].State, sims.list[0].ReasonCode = protocol.RemoteSimulatorOff, ""
	sims.mu.Unlock()
	ui.Post(app.RemoteDesktop.Simulators.Load)
	ui.WaitForGone(row+"-install", 10*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "tinydroid-phone/page")
	ui.Press(row)
	ui.WaitFor("id:remote-desktop-frame", 15*time.Second)
	if got := sims.told(); !slices.Equal(got, []string{"start tinydroid:default"}) {
		t.Fatalf("the host was told %q", got)
	}
	if fixture.ReadState(ui, app.RemoteDesktop.SimulatorsPage.Get) {
		t.Fatal("the list still covers the simulator")
	}
}

// PhoneRemoteDesktopPermissionNoticeAndDedup verifies that a phone paired without daemon.manage
// sees plain-language permission guidance instead of raw protocol permission strings or a broken
// Enable button, repeated failures never stack duplicate error cards, and owner pairing issues an
// Owner invitation by default.
func PhoneRemoteDesktopPermissionNoticeAndDedup(t *testing.T) {
	sims := &fakeSimulatorHost{list: []protocol.RemoteSimulator{
		{ID: "tinydroid:default", Name: "Tinydroid", System: "Android 11 (API 30)", State: protocol.RemoteSimulatorOff},
	}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "0.0.0.0:0", RemoteDesktopBackend: &noScreen{}, RemoteDesktopDevices: sims, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	parsedURL, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	localWSURL := "ws://127.0.0.1:" + parsedURL.Port() + "/ws"
	ownerCl := client.New(client.Options{URL: localWSURL}, client.EventHandlers{})
	if err := ownerCl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ownerCl.Close() })
	cfg, err := ownerCl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = false
	if _, err := ownerCl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}

	// 1. An owner phone opening Pair Device creates an Owner invitation so paired devices can manage remote desktop.
	ownerEnv := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}
	var ownerApp *state.AppState
	ownerUI := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ownerApp = state.NewAppState(cx, state.BootOptions{DaemonURL: localWSURL, SkipFirstRun: true})
		return fixture.RootOf(cx, ownerApp)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(ownerEnv.Idiom), nsgotest.Environment(ownerEnv), fixture.EnglishStorage(nil))
	ownerUI.WaitUntil(10*time.Second, func() bool {
		return fixture.ReadState(ownerUI, func() bool { return ownerApp.ConnStatus.Get() == "connected" })
	})
	ownerUI.Post(func() { ownerApp.PairDialogOpen.Set(true) })
	ownerUI.WaitUntil(10*time.Second, func() bool {
		return fixture.ReadState(ownerUI, func() string { return ownerApp.PairingLink.Get() }) != ""
	})
	invs, err := ownerCl.ListInvitations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(invs) == 0 || !slices.Equal(protocol.NormalizePermissions(invs[0].Permissions), protocol.NormalizePermissions(protocol.AllDaemonPermissions)) {
		t.Fatalf("pair dialog issued %+v, want full Owner permissions", invs)
	}
	// The dialog says so beside the code.
	ownerUI.WaitUntil(5*time.Second, func() bool {
		return slices.ContainsFunc(ownerUI.Texts(), func(text string) bool { return strings.Contains(text, "Owner: Full control") })
	})

	// 2. A phone paired as an Operator (without daemon.manage) sees plain-language guidance and no stacked error cards.
	home := fixture.StartTestDaemon(t)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Label: "Operator Phone", Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: home.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, app)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(ownerEnv.Idiom), nsgotest.Environment(ownerEnv), fixture.EnglishStorage(nil))
	ui.WaitUntil(10*time.Second, func() bool {
		return fixture.ReadState(ui, func() bool { return app.ConnStatus.Get() == "connected" })
	})
	ui.Post(func() {
		if err := app.AddHostFromPairing(inv.Link, "gcp-test"); err != nil {
			t.Error(err)
		}
	})
	ui.WaitUntil(10*time.Second, func() bool {
		return fixture.ReadState(ui, func() bool {
			return app.ActiveHostID.Get() == inv.Offer.ServerID && app.ConnStatus.Get() == "connected"
		})
	})
	if fixture.ReadState(ui, app.RemoteDesktop.CanManage) {
		t.Fatal("operator phone unexpectedly reports CanManage")
	}

	fixture.PressMobileTab(ui, "tab-settings")
	ui.WaitFor("id:more-surface", 5*time.Second)
	ui.Press("id:more-simulators")
	ui.WaitFor("id:remote-computer-"+inv.Offer.ServerID, 5*time.Second)
	ui.Press("id:remote-computer-" + inv.Offer.ServerID)
	ui.WaitFor("id:remote-desktop-notice", 5*time.Second)
	ui.WaitFor("text:This device may not control this computer", 5*time.Second)
	ui.WaitFor("text:make this device an owner", 5*time.Second)
	if ui.Exists("id:remote-desktop-enable") {
		t.Fatal("operator phone should not be offered Enable button")
	}
	for _, raw := range []string{"daemon.manage", "remote_desktop.start.request", "set_daemon_config_request"} {
		if ui.Exists("text:" + raw) {
			t.Fatalf("simulators page leaked raw permission string %q", raw)
		}
	}

	// Repeated attempts to enable remote desktop produce a single plain-language toast card.
	ui.Post(func() {
		app.RemoteDesktop.SetEnabled(true)
		app.RemoteDesktop.SetEnabled(true)
		app.RemoteDesktop.SetEnabled(true)
	})
	ui.Settle()
	if got := len(ui.QueryMounted("text:Owner")); got == 0 {
		t.Fatal("expected plain-language Owner guidance to be shown")
	}
	if waiting := fixture.ReadState(ui, func() int { return app.Toasts.Waiting() }); waiting != 0 {
		t.Fatalf("repeated identical errors stacked %d queued toasts, want 0", waiting)
	}
	for _, raw := range []string{"daemon.manage", "set_daemon_config_request"} {
		if ui.Exists("text:" + raw) {
			t.Fatalf("toast leaked raw permission string %q", raw)
		}
	}
}
