package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// A restart into an update leaves the daemon alone, whatever the user chose for a quit, and a restart that did not come changes nothing.
func TestARestartIntoAnUpdateKeepsTheDaemon(t *testing.T) {
	lc := &DaemonLifecycle{manage: true}
	if keep, _, _ := lc.prefs(); keep {
		t.Fatal("a quit keeps the daemon")
	}
	lc.setRestarting(true)
	if keep, manage, _ := lc.prefs(); !keep || !manage {
		t.Error("the restart stops the daemon")
	}
	lc.setRestarting(false)
	if keep, _, _ := lc.prefs(); keep {
		t.Error("the quit after a restart that did not come keeps the daemon")
	}
}

// A restart ends every window of the app, so it waits for what any of them has.
func TestAnUpdateWaitsForEveryWindow(t *testing.T) {
	var main, further *AppState
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		main, open = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true}), core.NewSignal(cx, true)
		return core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
			further = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true, FurtherWindow: true, MainWindow: main})
			return core.View{}
		}}
	})
	app.Settle()
	inUse := func() (in bool) {
		app.Post(func() { in = main.AppUpdate.InUse() })
		app.Settle()
		return in
	}
	if inUse() {
		t.Fatal("two empty windows are in use")
	}
	app.Post(func() { further.OpenFiles.Set([]OpenFileTab{{Path: "/tmp/notes.md", Original: "a", Content: "b"}}) })
	if !inUse() {
		t.Error("the restart loses a file of the further window")
	}
	app.Post(func() { further.OpenFiles.Set(nil) })
	var forget func()
	app.Post(func() { forget = further.AppUpdate.Typed(func() bool { return true }) })
	if !inUse() {
		t.Error("the restart loses text of the further window")
	}
	app.Post(func() { forget() })
	if inUse() {
		t.Error("text of a closed form holds the restart back")
	}
	app.Post(func() { further.OpenFiles.Set([]OpenFileTab{{Path: "/tmp/notes.md", Original: "a", Content: "b"}}) })
	app.Post(func() { open.Set(false) })
	app.Settle()
	if inUse() {
		t.Error("a window that is closed holds the restart back")
	}
}

// The app gives up a daemon that it is just starting, so a restart in the middle of an exchange would leave none.
func TestAnUpdateWaitsForTheExchangeOfTheDaemon(t *testing.T) {
	app, s := startCloudflare(t)
	for phase, want := range map[string]bool{UpdateWaiting: false, UpdatePreparing: true, UpdateReplacing: true, UpdateFailed: false} {
		var got bool
		app.Post(func() {
			s.Lifecycle.Updates.Current.Set(DaemonUpdate{To: "9.9.9.9", Phase: phase})
			got = s.AppUpdate.InUse()
		})
		app.Settle()
		if got != want {
			t.Errorf("%s: in use = %v, want %v", phase, got, want)
		}
	}
}
