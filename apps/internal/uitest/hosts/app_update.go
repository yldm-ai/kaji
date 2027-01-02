//go:build !js

package hosts

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// appUpdater stands in for package appupdate and notes what the app asks of it.
type appUpdater struct {
	mu        sync.Mutex
	prepared  []string
	watched   int
	confirmed int
	failed    string
	err       error
	tell      func() (from, to, failed string, ok bool)
}

func (u *appUpdater) Prepare(to string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.prepared = append(u.prepared, to)
	return u.err
}

func (u *appUpdater) Watch() error   { u.mu.Lock(); defer u.mu.Unlock(); u.watched++; return nil }
func (u *appUpdater) Confirm() error { u.mu.Lock(); defer u.mu.Unlock(); u.confirmed++; return nil }

func (u *appUpdater) Failed(version string) bool { return version == u.failed }

func (u *appUpdater) Tell() (from, to, failed string, ok bool) {
	u.mu.Lock()
	tell := u.tell
	u.tell = nil
	u.mu.Unlock()
	if tell == nil {
		return "", "", "", false
	}
	return tell()
}

func (u *appUpdater) counts() (prepared, watched, confirmed int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.prepared), u.watched, u.confirmed
}

// startUpdatingApp starts the app of a Mac. Its first check finds nothing, and offer has a later one find a version.
func startUpdatingApp(t *testing.T, u state.AppUpdater, more ...nsgotest.Option) (ui *nsgotest.App, app *state.AppState, offer func(version string)) {
	t.Helper()
	if !fixture.Headless() {
		t.Skip("the updater of a platform would look for a real update")
	}
	// The updater stages below it.
	t.Setenv("TMPDIR", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ui = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true, AppUpdates: u})
		app.AppUpdate.Idle = func() time.Duration { return 0 }
		return fixture.RootOf(cx, app)
	}, append([]nsgotest.Option{nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil),
		nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterSelf, ReadsManifest: true, AutomaticChecks: true, AutomaticDownloads: true, CheckInterval: time.Hour,
			Origin: core.UpdaterOrigin{Kind: core.UpdaterOriginBundle, Path: "/Applications/Kaji.app", Writable: true}})}, more...)...)
	ui.WaitFor("id:home-surface", 3*time.Second)
	return ui, app, func(version string) {
		ui.Update = func(bool) core.UpdateCheck {
			return core.UpdateCheck{App: "Kaji", Current: "0.1.0.0", Version: version, URL: "https://example.com/kaji/" + version,
				Download: "https://example.com/kaji-" + version + "-macos-arm64.dmg", SHA256: strings.Repeat("ab", 32), Size: 3}
		}
		// The next check is due within the hour.
		ui.Advance(71 * time.Minute)
	}
}

func appUpdatePhase(app *state.AppState, want state.AppUpdate) func() bool {
	return func() bool { return app.AppUpdate.Current.Get() == want }
}

// AppUpdatesWhileNobodyIsThere checks that the app finds an update within the hour, keeps the version it runs, and restarts into the new one only once nobody is at the computer and nothing is open that a restart would lose.
func AppUpdatesWhileNobodyIsThere(t *testing.T) {
	u := &appUpdater{}
	ui, app, offer := startUpdatingApp(t, u)
	offer("9.9.9.9")
	ready := state.AppUpdate{Phase: state.AppUpdateReady, To: "9.9.9.9"}
	fixture.WaitState(t, ui, 5*time.Second, appUpdatePhase(app, ready))
	fixture.OpenNotices(ui, "app-update-notice")
	ui.WaitFor("text:Installs while you are away, or when you quit. Your sessions keep running.", 3*time.Second)
	ui.Settle()
	ui.Screenshot("app-update-ready")
	stays := func(why string) {
		t.Helper()
		ui.Advance(2 * time.Minute)
		if _, watched, _ := u.counts(); watched != 0 || ui.Restarts != 0 {
			t.Fatalf("the app restarted while %s", why)
		}
	}
	stays("somebody was at the computer")

	// Away, but a file has changes that only this window has.
	app.AppUpdate.Idle = func() time.Duration { return time.Hour }
	app.OpenFiles.Set([]state.OpenFileTab{{Path: "/tmp/notes.md", Original: "a", Content: "b"}})
	stays("a file was not saved")
	app.OpenFiles.Set(nil)

	ui.Advance(time.Minute)
	ui.WaitUntil(5*time.Second, func() bool { return ui.Restarts == 1 })
	if prepared, watched, _ := u.counts(); prepared != 1 || watched != 1 {
		t.Errorf("kept the old version %d times and watched the new one %d times, want once each", prepared, watched)
	}
}

// AppLooksForUpdatesWhileItStaysOpen checks that an app without an AppUpdater, as on Linux, asks as often as updates.interval says although nobody leaves its window and comes back.
func AppLooksForUpdatesWhileItStaysOpen(t *testing.T) {
	ui, _, _ := startUpdatingApp(t, nil, nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}),
		nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterSelf, ReadsManifest: true, AutomaticChecks: true, CheckInterval: 10 * time.Minute}))
	checks := 0
	ui.Update = func(bool) core.UpdateCheck {
		checks++
		return core.UpdateCheck{App: "Kaji", Current: "0.1.0.0"}
	}
	for range 60 {
		ui.Advance(time.Minute)
	}
	// Each check waits for the next look, which comes every five minutes.
	if checks < 4 || checks > 6 {
		t.Errorf("looked %d times in an hour, want every ten minutes", checks)
	}
}

// AppUpdateNowOrNotAtAll checks the button, that a newer version takes the place of one that waits, and that a version that failed before is left alone.
func AppUpdateNowOrNotAtAll(t *testing.T) {
	t.Run("restart now", func(t *testing.T) {
		u := &appUpdater{}
		ui, app, offer := startUpdatingApp(t, u)
		offer("9.9.9.8")
		fixture.WaitState(t, ui, 5*time.Second, appUpdatePhase(app, state.AppUpdate{Phase: state.AppUpdateReady, To: "9.9.9.8"}))
		offer("9.9.9.9")
		fixture.WaitState(t, ui, 5*time.Second, appUpdatePhase(app, state.AppUpdate{Phase: state.AppUpdateReady, To: "9.9.9.9"}))
		fixture.OpenNotices(ui, "app-update-notice")
		ui.Press("id:app-update-restart-now")
		ui.WaitUntil(5*time.Second, func() bool { return ui.Restarts == 1 })
		if got := ui.Installs[len(ui.Installs)-1].Path; !strings.Contains(got, "9.9.9.9") {
			t.Errorf("installed %s", got)
		}
	})
	t.Run("a version that failed", func(t *testing.T) {
		u := &appUpdater{failed: "9.9.9.9", tell: func() (from, to, failed string, ok bool) {
			return "0.1.0.0", "9.9.9.9", "it ended while it started", true
		}}
		ui, app, offer := startUpdatingApp(t, u)
		app.AppUpdate.Idle = func() time.Duration { return time.Hour }
		fixture.OpenNotices(ui, "app-update-notice")
		ui.WaitFor("text:9.9.9.9 did not work", 3*time.Second)
		ui.Settle()
		ui.Screenshot("app-update-failed")
		ui.Press("id:app-update-dismiss")
		ui.WaitForGone("id:sidebar-notices", 3*time.Second)
		offer("9.9.9.9")
		ui.Advance(10 * time.Minute)
		if prepared, _, _ := u.counts(); prepared != 0 || ui.Restarts != 0 {
			t.Error("the version that failed is installed again")
		}
		// Neither does a quit install it.
		ui.RequestQuit(false)
		if ui.Quits != 1 || len(ui.Installs) != 0 {
			t.Errorf("%d quits installed %v", ui.Quits, ui.Installs)
		}
	})
	t.Run("no copy of the old version", func(t *testing.T) {
		u := &appUpdater{err: errors.New("the disk is full")}
		ui, app, offer := startUpdatingApp(t, u)
		app.AppUpdate.Idle = func() time.Duration { return time.Hour }
		offer("9.9.9.9")
		ui.WaitUntil(5*time.Second, func() bool { prepared, _, _ := u.counts(); return prepared > 0 })
		ui.Advance(10 * time.Minute)
		if ui.Restarts != 0 {
			t.Error("the app restarted into a version that it could not come back from")
		}
	})
}

// AppUpdateWorked checks that a new version says so and that it counts as one that works.
func AppUpdateWorked(t *testing.T) {
	u := &appUpdater{tell: func() (from, to, failed string, ok bool) { return "0.1.0.0", "0.1.0.1", "", true }}
	ui, _, _ := startUpdatingApp(t, u)
	ui.WaitFor("text:was updated to 0.1.0.1", 3*time.Second)
	if _, _, confirmed := u.counts(); confirmed != 0 {
		t.Error("the version counts as one that works at once")
	}
	ui.Advance(time.Minute)
	if _, _, confirmed := u.counts(); confirmed != 1 {
		t.Errorf("confirmed %d times", confirmed)
	}
}
