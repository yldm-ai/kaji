//go:build !js

package navigation

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DesktopSessionActivity covers the sidebar's rows of workspaces at work: each says what its session does and for how long its turn has run.
func DesktopSessionActivity(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	var clock func() time.Time
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		clock = cx.Now
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1280, 1500), nsgotest.Idiom(core.IdiomDesktop), fixture.ByStatus())
	fixture.WaitState(t, app, 8*time.Second, func() bool { return len(st.Providers.GetUntracked()) > 0 })
	app.Settle()
	fixture.SeedSpaces(app, st, clock, "Mac Studio")
	fixture.SetActivities(app, st, clock, map[string]protocol.ActivityKind{"search": protocol.ActivityTesting, "relay": protocol.ActivityWriting, "invoice": protocol.ActivityBuilding, "main": protocol.ActivityCommand})
	app.WaitFor("id:sidebar-section-inbox:working", 3*time.Second)
	if !app.Exists("id:ws-row-search") {
		app.Press("id:sidebar-section-inbox:working")
	}
	app.WaitFor("id:ws-row-search", 3*time.Second)
	app.HoverOut()
	app.Settle()
	app.Screenshot("session-activity/sidebar")
	for id, says := range map[string]string{"search": "Running tests", "relay": "Writing code", "invoice": "Compiling", "main": "Running command"} {
		if got := app.WaitFor("id:ws-activity-"+id, 3*time.Second).Text; got != says {
			t.Errorf("the row of %s says %q, want %q", id, got, says)
		}
		if got := app.Find("id:ws-state-" + id).Text; got != "3m" {
			t.Errorf("the row of %s says its turn has run %q, want 3m", id, got)
		}
	}
	// What a session does must not take the room of its workspace's name.
	title := "id:ws-row-relay >> text:relay-reconnect"
	busy := app.Find(title).Frame.Size.Width
	fixture.SetActivities(app, st, clock, map[string]protocol.ActivityKind{"relay": ""})
	app.WaitForGone("id:ws-activity-relay", 3*time.Second)
	// One that nothing comes from any more does not look like one that works.
	fixture.SetActivities(app, st, clock, map[string]protocol.ActivityKind{"search": protocol.ActivityQuiet})
	fixture.WaitState(t, app, 3*time.Second, func() bool {
		return app.Exists("id:ws-activity-search") && app.Find("id:ws-activity-search").Text == "Gone quiet"
	})
	app.Screenshot("session-activity/quiet")
	if quiet := app.Find(title).Frame.Size.Width; busy != quiet {
		t.Errorf("the name of a workspace is %v wide while its session writes code, and %v otherwise", busy, quiet)
	}
}
