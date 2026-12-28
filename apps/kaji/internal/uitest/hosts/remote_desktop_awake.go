//go:build !js

package hosts

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// RemoteDesktopKeepsThePhoneOn watches a computer from a phone, a tablet and another computer: the phone and the tablet keep their display on while the picture is live, not after it ended or was closed, and the computer never does.
func RemoteDesktopKeepsThePhoneOn(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("only the headless platform records what keeps the display on")
	}
	for _, device := range []struct {
		name  string
		env   core.Environment
		w, h  core.Points
		holds int
	}{
		{"iPhone", core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844, 1},
		{"Android tablet", core.Environment{OS: core.OSAndroid, Idiom: core.IdiomTablet}, 1180, 820, 1},
		{"Mac", core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1100, 760, 0},
	} {
		t.Run(device.name, func(t *testing.T) {
			ui, d, app, _ := startRemoteDesktopApp(t, device.env, device.w, device.h)
			ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
			cl := fixture.DialTestDaemon(t, d)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cfg, err := cl.GetDaemonConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg.RemoteDesktop = true
			if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			holds := func(when string, want int) {
				t.Helper()
				ui.Settle()
				if len(ui.Awake) != want {
					t.Fatalf("%s: %d holds keep the display on, want %d: %+v", when, len(ui.Awake), want, ui.Awake)
				}
				for _, h := range ui.Awake {
					if !h.Display {
						t.Fatalf("%s: %+v leaves the display to turn off", when, h)
					}
				}
			}
			holds("before", 0)

			watch := func() {
				t.Helper()
				ui.Post(app.RemoteDesktop.Show)
				ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
				holds("while the picture is live", device.holds)
			}
			watch()
			if err := cl.StopAllRemoteDesktop(ctx); err != nil {
				t.Fatal(err)
			}
			ui.WaitUntil(10*time.Second, func() bool { return app.RemoteDesktop.Phase.Get() == state.RemoteDesktopEnded })
			holds("after the computer ended it", 0)
			watch()
			ui.Post(app.RemoteDesktop.Close)
			ui.WaitForGone("id:remote-desktop-frame", 3*time.Second)
			holds("after closing it", 0)
			if len(ui.AwakeHolds) != 2*device.holds {
				t.Fatalf("the display was held %d times in two sessions: %+v", len(ui.AwakeHolds), ui.AwakeHolds)
			}
		})
	}
}
