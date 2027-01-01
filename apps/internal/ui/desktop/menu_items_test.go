//go:build !js

package desktop

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The menus took Stop, Save and Toggle explorer on every page, where nothing happened, or what is not on screen changed.
func TestMenusDimWhatHasNothingToActOn(t *testing.T) {
	var a *state.AppState
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{Client: ADE, App: a}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	dimmed := func(menu, item string) bool {
		t.Helper()
		for _, m := range view.Menu {
			for _, it := range m.Items {
				if m.Label == menu && it.Label == item {
					return it.Disabled
				}
			}
		}
		t.Fatalf("no menu item %s > %s", menu, item)
		return false
	}
	items := [][2]string{{"File", "Save"}, {"View", "Toggle explorer"}, {"Session", "Stop"}}
	view.Settle()
	for _, it := range items {
		if !dimmed(it[0], it[1]) {
			t.Errorf("%s can be chosen on Home", it[1])
		}
	}
	view.Post(func() {
		a.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/repo", Title: "Login"}})
		a.Sessions.Set([]protocol.SessionSnapshot{{ID: "s", WorkspaceID: "w", Provider: "demo", Status: protocol.SessionStatusRunning}})
		a.SelectedWorkspaceID.Set("w")
		a.SelectedSessionID.Set("s")
		a.OpenFilePath.Set("README.md")
		a.ActiveNav.Set(state.NavWorkspace)
	})
	view.Settle()
	if !dimmed("File", "Save") {
		t.Error("Save can be chosen while the chat covers the open file")
	}
	view.Post(func() { a.ActivePane.Set(state.PaneEditor) })
	view.Settle()
	for _, it := range items {
		if dimmed(it[0], it[1]) {
			t.Errorf("%s is dimmed in a workspace that runs a turn", it[1])
		}
	}
}
