//go:build unix && !ios && !android

package state

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

// The app does not guess where a daemon listens on this computer, so a test that names no address cannot reach the daemon of whoever runs it.
func TestNoAddressIsGuessedOnAComputer(t *testing.T) {
	elsewhere := HostEntry{ID: "elsewhere", Name: "Elsewhere", URL: "ws://127.0.0.1:1/ws"}
	for name, opts := range map[string]BootOptions{
		"a window":         {SkipFirstRun: true, Host: &elsewhere},
		"a further window": {SkipFirstRun: true, Host: &elsewhere, FurtherWindow: true, LocalHomeDir: t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			var s *AppState
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = NewAppState(cx, opts)
				return core.View{}
			}, nsgotest.Idiom(core.IdiomDesktop))
			if url, err := s.localDaemonURL(0); url != "" || !errors.Is(err, errNoLocalDaemon) {
				t.Fatalf("address %q, error %v", url, err)
			}
		})
	}
}

// A further window that got no address from the first one finds the daemon that runs by now, whatever port that has.
func TestFurtherWindowFindsTheRunningDaemon(t *testing.T) {
	cli, _ := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	if _, err := localdaemon.StartManaged(home, "127.0.0.1:0", 0); err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{FurtherWindow: true, LocalHomeDir: home, SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if got, want := s.Hosts.GetUntracked()[0].URL, localdaemon.Running(home); got != want {
		t.Fatalf("connected to %q, the daemon of this home is at %q", got, want)
	}
}
