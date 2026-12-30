//go:build unix && !ios && !android

package state

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

// A daemon of this computer that did not start says why, and is started again when the user tries again.
func TestLocalDaemonStartsAgainOnRetry(t *testing.T) {
	cli, _ := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	if err := os.Rename(cli, cli+".away"); err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" && s.ConnError.GetUntracked() != "" })
	if s.ActiveHostID.GetUntracked() != "local" {
		t.Fatalf("the failure is about host %q", s.ActiveHostID.GetUntracked())
	}

	if err := os.Rename(cli+".away", cli); err != nil {
		t.Fatal(err)
	}
	app.Post(s.Reconnect)
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if got := s.ConnError.GetUntracked(); got != "" {
		t.Fatalf("a connected daemon still shows %q", got)
	}
	if hosts := s.Hosts.GetUntracked(); len(hosts) == 0 || hosts[0].URL == "" {
		t.Fatalf("the address of the started daemon was not kept: %+v", hosts)
	}
}

// A daemon that came up after its start failed is taken over when the user comes back to the app, so the app can still stop and update it.
func TestLocalDaemonIsTakenOverOnReturn(t *testing.T) {
	cli, _ := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	if err := os.Rename(cli, cli+".away"); err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })

	if err := os.Rename(cli+".away", cli); err != nil {
		t.Fatal(err)
	}
	if _, err := localdaemon.StartManaged(home, "127.0.0.1:0", 0); err != nil {
		t.Fatal(err)
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.SetEnvironment(core.Environment{})
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if s.localHandle() == nil {
		t.Fatal("the app does not manage the daemon it connected to")
	}
}

// Quitting while the daemon still starts ends it, since nobody would stop it later, unless the user keeps the daemon running after the app quits.
func TestQuittingEndsADaemonThatStarts(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run("keep "+strconv.FormatBool(keep), func(t *testing.T) {
			cli, _ := makeStateTestCLIs(t)
			home, started := t.TempDir(), filepath.Join(t.TempDir(), "pid")
			t.Setenv("KAJI_CLI_PATH", cli)
			t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
			t.Setenv(stateTestSlowStartEnv, started)
			t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
			pid := 0
			t.Run("app", func(t *testing.T) {
				var s *AppState
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					s = NewAppState(cx, BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true})
					return core.View{}
				}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
				app.WaitUntil(30*time.Second, func() bool {
					data, _ := os.ReadFile(started)
					pid, _ = strconv.Atoi(string(data))
					return pid != 0
				})
				app.Post(func() { s.SetKeepDaemonRunning(keep) })
				app.Settle()
			})
			if t.Failed() {
				return
			}
			// The app has quit.
			if alive := control.ProcessAlive(pid); alive != keep {
				t.Fatalf("the daemon that was starting runs: %v", alive)
			}
			if !keep {
				return
			}
			for deadline := time.Now().Add(40 * time.Second); ; time.Sleep(100 * time.Millisecond) {
				if inst, ok, err := control.Find(home); err == nil && ok && inst.Healthy && inst.PID == pid {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the daemon to keep did not come up")
				}
			}
			// What the app began must not stop it afterwards either.
			time.Sleep(time.Second)
			if !control.ProcessAlive(pid) {
				t.Fatal("the daemon to keep was stopped")
			}
		})
	}
}

// Quitting also ends a daemon whose start took longer than the app waited, which the app has not taken over.
func TestQuittingEndsADaemonThatIsLate(t *testing.T) {
	cli, _ := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv(stateTestSlowStartEnv, filepath.Join(t.TempDir(), "pid"))
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	_, err := control.Start(control.StartOptions{Home: home, Binary: cli, Args: []string{"--desktop-managed"}, Timeout: 500 * time.Millisecond})
	var late *control.LateError
	if !errors.As(err, &late) {
		t.Fatalf("a slow daemon gives %v", err)
	}
	t.Run("app", func(t *testing.T) {
		var s *AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", LocalHomeDir: home, SkipFirstRun: true})
			return core.View{}
		}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
		app.Post(func() { s.noteLateDaemon(err) })
		app.Settle()
		if !control.ProcessAlive(late.PID) {
			t.Fatal("the daemon ended before the app quit")
		}
	})
	if control.ProcessAlive(late.PID) {
		t.Fatal("the late daemon still runs")
	}
}
