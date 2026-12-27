//go:build !js && !android

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A long place is cut short in its own room and does not run into the status and the branch beside it.
func TestHeaderCutsALongPlaceShort(t *testing.T) {
	end := func(b core.Bounds) core.Points { return b.Origin.X + b.Size.Width }
	for _, width := range []core.Points{560, 700, 900} {
		var s *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
			s.Projects.Set([]protocol.Project{{ID: "p", Name: "quarterly-sales-report"}})
			s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Update the charts of the last quarter", Cwd: "/work", CreatedAt: cx.WallTime()}})
			s.SelectedWorkspaceID.Set("w")
			s.CheckoutStatus.Set(&protocol.CheckoutStatus{Branch: "main"})
			return DesktopHeader(cx, s)
		}, nsgotest.Size(width, 60))
		app.Settle()
		place, status, branch := app.Find("id:ws-breadcrumbs").Bounds(), app.Find("id:ws-header-status").Bounds(), app.Find("id:btn-branch-switcher").Bounds()
		if end(place) > status.Origin.X {
			t.Errorf("%v pt wide: the place ends at %v, past the status at %v", width, end(place), status.Origin.X)
		}
		if end(status) > branch.Origin.X {
			t.Errorf("%v pt wide: the status ends at %v, past the branch at %v", width, end(status), branch.Origin.X)
		}
	}
}

// While the state of the checkout is read nothing stands behind the divider, so it is not there either.
func TestHeaderDividesOnlyWhatIsThere(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Update the charts", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		return DesktopHeader(cx, s)
	}, nsgotest.Size(900, 60))
	app.Settle()
	if app.Exists("id:ws-header-divider") {
		t.Error("a divider stands before nothing")
	}
	if app.Exists("id:ship-primary") || app.Exists("id:ship-menu") {
		t.Error("the header offers steps of a checkout it has not read")
	}
	app.Post(func() { s.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "main"}) })
	app.Settle()
	if !app.Exists("id:ws-header-divider") || !app.Exists("id:btn-branch-switcher") {
		t.Error("the branch is not set apart from the place")
	}
	app.Post(func() { s.CheckoutStatus.Set(nil) })
	app.Settle()
	if app.Exists("id:ws-header-divider") {
		t.Error("the divider stays without the branch")
	}
}
