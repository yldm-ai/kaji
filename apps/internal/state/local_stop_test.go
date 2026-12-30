//go:build unix && !ios && !android

package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

// startWithLocalDaemon is an app connected to a daemon it started on this computer, in home.
func startWithLocalDaemon(t *testing.T) (app *nsgotest.App, s *AppState, home string) {
	t.Helper()
	cli, _ := makeStateTestCLIs(t)
	home = t.TempDir()
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.localHandle() != nil })
	return app, s, home
}

// A daemon that could not be stopped stays the app's: it can be stopped again, and a lost connection to it is made again.
func TestLocalDaemonThatDidNotStopStaysTheApps(t *testing.T) {
	app, s, home := startWithLocalDaemon(t)
	record := filepath.Join(home, "kaji.pid")
	kept, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(record, kept, 0o600) })
	if err := os.WriteFile(record, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	idle := func() bool { return s.Lifecycle.Busy.GetUntracked() == "" }
	app.Post(s.StopLocalDaemon)
	app.WaitUntil(20*time.Second, idle)
	if err := os.WriteFile(record, kept, 0o600); err != nil {
		t.Fatal(err)
	}
	if s.localHandle() == nil || s.Lifecycle.Mode.GetUntracked() == "stopped" {
		t.Fatal("the app forgot the daemon that still runs")
	}
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.dialing(s.shownDial) })

	app.Post(s.StopLocalDaemon)
	app.WaitUntil(30*time.Second, func() bool { return s.Lifecycle.Mode.GetUntracked() == "stopped" })
	if s.localHandle() != nil {
		t.Fatal("the app holds a daemon that was stopped")
	}
}

// Stopping this computer's daemon leaves the retries for another computer on screen alone.
func TestStoppingTheLocalDaemonKeepsAnotherHostsRetries(t *testing.T) {
	app, s, _ := startWithLocalDaemon(t)
	host := startSwitchedHost(t)
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: "ws://" + host.addr + "/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "far" && host.dials.Load() > 0 })
	app.Post(s.StopLocalDaemon)
	app.WaitUntil(30*time.Second, func() bool { return s.Lifecycle.Mode.GetUntracked() == "stopped" })
	far, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { far.Close() })
	host.target.Store(new(far.Addr()))
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
}

// An update whose restart did not begin because the connection was made anew waits again.
func TestDaemonUpdateWaitsAgainWhenTheConnectionChanged(t *testing.T) {
	app, s, home := startWithLocalDaemon(t)
	_, next := makeStateTestCLIs(t)
	t.Setenv("KAJI_CLI_PATH", next)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "")
	ld, err := localdaemon.Launch(localdaemon.LaunchOptions{Home: home, PreferManaged: true, AppVersion: "0.2.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ld.Detach)
	pending := ld.PendingUpdate()
	if pending == nil {
		t.Fatal("no update is pending")
	}
	var began DaemonUpdate
	app.Post(func() {
		s.mu.Lock()
		s.localDaemon = ld
		s.mu.Unlock()
		s.offerDaemonUpdate(pending)
		s.RestartDaemonForUpdate()
		began = s.Lifecycle.Updates.Current.GetUntracked()
		s.mu.Lock()
		s.client = nil
		s.mu.Unlock()
	})
	app.WaitUntil(10*time.Second, func() bool { return s.Lifecycle.Updates.Current.GetUntracked().Phase != UpdatePreparing })
	if began.Phase != UpdatePreparing {
		t.Fatalf("the update began as %+v", began)
	}
	if up := s.Lifecycle.Updates.Current.GetUntracked(); up.Phase != UpdateWaiting || up.To != pending.To {
		t.Fatalf("the update is now %+v", up)
	}
}
