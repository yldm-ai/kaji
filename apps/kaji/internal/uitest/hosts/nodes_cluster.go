//go:build !js

package hosts

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeVersions stands in for a daemon that can replace itself.
type fakeVersions struct {
	mu      sync.Mutex
	st      protocol.DaemonVersions
	actions chan protocol.DaemonVersionAction
}

func (f *fakeVersions) status() protocol.DaemonVersions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakeVersions) change(edit func(*protocol.DaemonVersions)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit(&f.st)
}

func (f *fakeVersions) act(req protocol.DaemonVersionAction) error {
	f.actions <- req
	return nil
}

// startNodesCluster runs the app on a daemon that cannot replace itself and links to one that can. A third is saved in the app only.
func startNodesCluster(t *testing.T, w, h core.Points, idiom core.Idiom, appearance string) (app *nsgotest.App, versions *fakeVersions, card string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	start := func(cpu float64, v *fakeVersions) *server.Daemon {
		opts := server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
			total, free := uint64(32<<30), uint64(24<<30)
			return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
		}}
		if v != nil {
			opts.Versions, opts.VersionAction = v.status, v.act
		}
		d, err := server.Start(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	started := time.Now().Add(-26 * time.Hour)
	versions = &fakeVersions{actions: make(chan protocol.DaemonVersionAction, 4), st: protocol.DaemonVersions{
		Version:  "0.1.1.5",
		Rollout:  &protocol.DaemonRollout{Action: protocol.DaemonUpdate, From: "0.1.1.4", To: "0.1.1.5", State: protocol.RolloutDone, StartedAt: started},
		Update:   &protocol.AutoUpdateStatus{State: protocol.AutoUpdateCurrent, Latest: "0.1.1.5"},
		Previous: "0.1.1.4",
	}}
	laptop, build, spare := start(96, nil), start(12, versions), start(20, nil)
	link, err := fixture.DialTestDaemon(t, laptop).AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: build.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal([]state.HostEntry{{ID: "spare", Name: "Spare", URL: spare.WSURL()}})
	if err != nil {
		t.Fatal(err)
	}
	pref, err := json.Marshal(map[string]any{"version": 0, "value": string(saved)})
	if err != nil {
		t.Fatal(err)
	}
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.RootFor(cx, state.BootOptions{DaemonURL: laptop.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: appearance}, idiom)
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": string(pref)}))
	app.Settle()
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings") || app.Exists("id:tab-bar")
	})
	if idiom == core.IdiomPhone {
		fixture.PressMobileTab(app, "tab-settings")
	} else {
		app.Press("id:nav-settings")
		app.WaitFor("id:screen-settings", 5*time.Second)
	}
	fixture.SelectSettingsSection(app, "hosts")
	return app, versions, "settings-node-" + link.ID
}

// NodesCluster checks that the Hosts cards show the version of a computer's daemon, follow it live, and ask before they update or roll back.
func NodesCluster(t *testing.T) {
	for _, appearance := range []string{"dark", "light"} {
		t.Run(appearance, func(t *testing.T) {
			app, versions, card := startNodesCluster(t, 1280, 1000, core.IdiomDesktop, appearance)
			// The clock of a test stands still, so each step moves it to the next refresh.
			until := func(what string, cond func() bool) {
				t.Helper()
				deadline := time.Now().Add(20 * time.Second)
				delay := 2 * time.Millisecond
				for !cond() {
					if time.Now().After(deadline) {
						t.Fatalf("%s: not in time\n%s", what, app.Dump())
					}
					app.Advance(time.Second)
					app.Settle()
					time.Sleep(delay)
					delay = fixture.NextPollDelay(delay, 20*time.Millisecond)
				}
			}
			shows := func(sel string) {
				t.Helper()
				until(sel, func() bool { return app.Exists(sel) })
			}
			expect := func(want protocol.DaemonVersionAction) {
				t.Helper()
				select {
				case got := <-versions.actions:
					if got != want {
						t.Fatalf("action %+v, want %+v", got, want)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("no action, want %+v", want)
				}
			}
			cluster := "id:" + card + "-cluster"
			shows(cluster + "-updates >> text:Changed from v0.1.1.4 to v0.1.1.5")
			shows("id:" + card + "-placement >> text:Next task goes here")
			shows("id:" + card + "-placement >> text:/CPU 80%, memory 85%/")
			shows("text:No automatic tasks: no CPU left below 80%")
			shows("id:settings-node-spare-placement >> text:No automatic tasks: not linked to the current computer")
			shows("id:settings-node-spare-placement >> text:0 of 8 sessions")
			if app.Exists("id:settings-node-spare-cluster") {
				t.Error("a daemon that cannot replace itself offers to")
			}
			app.ScrollIntoView(cluster + "-updates")
			app.Settle()
			app.Screenshot("nodes-cluster/desktop-" + appearance)

			// A canceled question changes nothing.
			until("roll back is possible", func() bool { return app.Enabled(cluster + "-rollback") })
			app.Press(cluster + "-rollback")
			app.WaitFor("text:Roll back Build Server to v0.1.1.4?", 3*time.Second)
			app.Press("id:settings-nodes-confirm-cancel")
			app.WaitForGone("id:settings-nodes-confirm", 3*time.Second)
			if len(versions.actions) != 0 {
				t.Fatal("a canceled rollback reached the daemon")
			}
			app.Press(cluster + "-rollback")
			app.WaitFor("id:settings-nodes-confirm-go", 3*time.Second)
			app.Press("id:settings-nodes-confirm-go")
			expect(protocol.DaemonVersionAction{Action: protocol.DaemonRollBack})

			until("an update is possible", func() bool { return app.Enabled(cluster + "-update") })
			app.Press(cluster + "-update")
			app.WaitFor("text:Update the daemon on Build Server now?", 3*time.Second)
			app.Settle()
			app.Screenshot("nodes-cluster/update-" + appearance)
			app.Press("id:settings-nodes-confirm-go")
			expect(protocol.DaemonVersionAction{Action: protocol.DaemonUpdate})

			// A rollout that someone else started shows up by itself and holds the actions.
			versions.change(func(st *protocol.DaemonVersions) {
				st.Rollout = &protocol.DaemonRollout{Action: protocol.DaemonUpdate, From: "0.1.1.5", To: "0.1.1.6", State: protocol.RolloutRunning, StartedAt: time.Now()}
			})
			shows(cluster + "-rollout-state >> text:Updating")
			if app.Enabled(cluster + "-rollback") {
				t.Error("the actions are open during a rollout")
			}
			app.Settle()
			app.Screenshot("nodes-cluster/rolling-" + appearance)
		})
	}
}

// NodesClusterPhone checks that the version of a card's daemon and its actions fit a narrow phone.
func NodesClusterPhone(t *testing.T) {
	app, _, card := startNodesCluster(t, 390, 844, core.IdiomPhone, "dark")
	cluster, limits := "id:"+card+"-cluster", "id:"+card+"-placement >> text:/^Limits/"
	// The load of a linked computer can come later than its version.
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists(cluster+"-rollback") && app.Exists(limits)
	})
	for _, width := range []core.Points{390, 320} {
		app.Resize(width, 844)
		app.ScrollIntoView(cluster + "-updates")
		app.Settle()
		for _, id := range []string{"-rollback", "-update"} {
			if f := app.Find(cluster + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
				t.Errorf("%s leaves a screen %v wide: %+v", id, width, f)
			}
		}
		box, line := app.Find("id:"+card).WindowFrame(), app.Find(limits).WindowFrame()
		if line.Origin.X+line.Size.Width > box.Origin.X+box.Size.Width {
			t.Errorf("the limits %+v leave the card %+v on a screen %v wide", line, box, width)
		}
		app.Screenshot("nodes-cluster/phone-" + strconv.Itoa(int(width)))
	}
}
