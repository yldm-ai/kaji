//go:build !js

package hosts

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DaemonCluster checks that Settings > Daemon shows the version of a host's daemon and its last change, and asks before it rolls back.
func DaemonCluster(t *testing.T) {
	started := time.Now().Add(-26 * time.Hour)
	st := protocol.DaemonVersions{
		Version:  "0.1.1.5",
		Rollout:  &protocol.DaemonRollout{Action: protocol.DaemonUpdate, From: "0.1.1.5", To: "0.1.1.6", State: protocol.RolloutFailed, Error: "cannot read the database", StartedAt: started},
		Update:   &protocol.AutoUpdateStatus{State: protocol.AutoUpdateFailed, Latest: "0.1.1.6"},
		Previous: "0.1.1.4",
	}
	actions := make(chan protocol.DaemonVersionAction, 4)
	d, err := server.Start(server.Options{
		HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0",
		Versions:      func() protocol.DaemonVersions { return st },
		VersionAction: func(req protocol.DaemonVersionAction) error { actions <- req; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, app)
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	expect := func(want protocol.DaemonVersionAction) {
		t.Helper()
		select {
		case got := <-actions:
			if got != want {
				t.Fatalf("action %+v, want %+v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no action, want %+v", want)
		}
	}

	ui.WaitFor("id:home-surface", 5*time.Second)
	showDemoHostname(ui, app)
	ui.Press("id:nav-settings")
	ui.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(ui, "daemon")
	ui.WaitFor("id:cluster-rollout-state >> text:Failed", 5*time.Second)
	ui.WaitFor("text:Did not change to v0.1.1.6: cannot read the database", 3*time.Second)
	ui.ScrollIntoView("id:cluster-updates")
	ui.Settle()
	ui.Screenshot("daemon-cluster")

	ui.WaitUntil(3*time.Second, func() bool { return ui.Enabled("id:cluster-rollback") })
	ui.Press("id:cluster-rollback")
	ui.WaitFor("text:Roll back to v0.1.1.4?", 3*time.Second)
	ui.Settle()
	ui.Screenshot("daemon-cluster-rollback")
	ui.Press("id:cluster-confirm-cancel")
	ui.WaitForGone("id:cluster-confirm", 3*time.Second)
	if len(actions) != 0 {
		t.Fatal("a canceled rollback reached the daemon")
	}
	ui.Press("id:cluster-rollback")
	ui.WaitFor("id:cluster-confirm-go", 3*time.Second)
	ui.Press("id:cluster-confirm-go")
	expect(protocol.DaemonVersionAction{Action: protocol.DaemonRollBack})

	// An update interrupts nothing and starts at once.
	ui.WaitUntil(3*time.Second, func() bool { return ui.Enabled("id:cluster-update") })
	ui.Press("id:cluster-update")
	expect(protocol.DaemonVersionAction{Action: protocol.DaemonUpdate})
}
