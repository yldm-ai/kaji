//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOtherNoticesStayClosed opens the notices behind "+1" and goes to a workspace that has none and back. Escape closes them first, before it does anything else.
func TestOtherNoticesStayClosed(t *testing.T) {
	var s *state.AppState
	other := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "fork", Title: "Fork", Archived: true, UntrustedSource: &protocol.UntrustedWorkspaceSource{Number: 7, HeadRepository: "fork/widgets"}}, {ID: "own", Title: "Own"}})
		s.SelectedWorkspaceID.Set("fork")
		cx.OnBackPress(func() bool { other++; return true })
		return statusBar(cx, s)
	}, nsgotest.Size(1200, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	list := "id:archived-workspace-banner"
	open := func() {
		t.Helper()
		app.Press("id:workspace-status-more")
		app.WaitFor(list, 3*time.Second)
	}
	open()
	app.Key("escape")
	app.WaitForGone(list, 3*time.Second)
	if other != 0 {
		t.Error("Escape did something else while the notices were open")
	}

	open()
	app.Post(func() { s.SelectedWorkspaceID.Set("own") })
	app.WaitForGone("id:workspace-status-bar", 3*time.Second)
	app.Post(func() { s.SelectedWorkspaceID.Set("fork") })
	app.WaitFor("id:workspace-status-more", 3*time.Second)
	app.Advance(time.Second)
	if app.Exists(list) {
		t.Error("the notices open by themselves")
	}
}
