//go:build !js

package navigation

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DisplaySleep checks that nothing Kaji Studio draws keeps the display on: the campus, the office, the city, the beach, and the canvas of a swarm at work.
func DisplaySleep(t *testing.T) {
	fixture.InStudio(t)
	if !fixture.Headless() {
		t.Skip("only the headless platform records what keeps the display on")
	}
	for _, place := range []struct{ travel, scene string }{{"travel-city", "city-street"}, {"travel-beach", "beach-scene"}} {
		t.Run(place.scene, func(t *testing.T) {
			// Storage without the tools preference starts on the campus.
			app, _ := fixture.StartTestApp(t, 1440, 960, nsgotest.NoGPU(), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
			app.WaitFor("id:campus-map", 10*time.Second)
			keepsNoDisplayOn(t, app, "the campus")
			app.Press("id:sky-compass")
			app.WaitFor("id:"+place.travel, 6*time.Second)
			app.Settle()
			app.Press("id:" + place.travel)
			app.WaitFor("id:"+place.scene, 5*time.Second)
			keepsNoDisplayOn(t, app, place.scene)
		})
	}
	t.Run("office", func(t *testing.T) {
		app, st, _ := startDisplaySleepApp(t, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
		app.Post(func() { st.ActiveNav.Set(state.NavStudio) })
		app.WaitFor("id:studio-floor", 10*time.Second)
		app.WaitForGone("id:studio-loading", 8*time.Second)
		keepsNoDisplayOn(t, app, "the office")
	})
	t.Run("canvas on a desktop", func(t *testing.T) {
		canvasKeepsNoDisplayOn(t, "the canvas on a desktop", nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	})
}

// DisplaySleepPhone checks the same of the canvas on a phone.
func DisplaySleepPhone(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("only the headless platform records what keeps the display on")
	}
	canvasKeepsNoDisplayOn(t, "the canvas on a phone", nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
}

// keepsNoDisplayOn checks AwakeHolds, which has every hold the app ever took, also one that lasted for a frame.
func keepsNoDisplayOn(t *testing.T, app *nsgotest.App, scene string) {
	t.Helper()
	app.Advance(3 * time.Second)
	if len(app.AwakeHolds) != 0 {
		t.Errorf("%s keeps the display on: %+v", scene, app.AwakeHolds)
	}
}

// startDisplaySleepApp opens the app on a daemon of its own, for which create makes workspaces and returns their IDs.
func startDisplaySleepApp(t *testing.T, opts ...nsgotest.Option) (app *nsgotest.App, st *state.AppState, create func(protocol.CreateWorkspaceRequest) string) {
	t.Helper()
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	cl := fixture.DialTestDaemon(t, d)
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, append(opts, nsgotest.NoGPU(), fixture.EnglishStorage(nil))...)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })
	return app, st, func(req protocol.CreateWorkspaceRequest) string {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.SwarmMaxLoad = 1_000_000 // whatever else this computer does
		if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		res, err := cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID
	}
}

func canvasKeepsNoDisplayOn(t *testing.T, scene string, opts ...nsgotest.Option) {
	t.Helper()
	app, st, create := startDisplaySleepApp(t, opts...)
	id := create(protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Sunset", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Lead painter"}, InitialPrompt: "Paint a small sunset with a swarm"})
	fixture.WaitState(t, app, 15*time.Second, func() bool {
		return slices.ContainsFunc(st.Workspaces.Get(), func(ws protocol.Workspace) bool { return ws.ID == id })
	})
	app.Post(func() { st.SelectWorkspace(id) })
	fixture.WaitState(t, app, 15*time.Second, func() bool { return st.CanvasSession() != "" })
	app.Post(func() { st.OpenWorkspacePane(id, state.PaneCanvas) })
	app.WaitFor("id:canvas-picture", 5*time.Second)
	app.WaitForGone("label:Canvas, 0 workers at work", 10*time.Second)
	keepsNoDisplayOn(t, app, scene)
}
