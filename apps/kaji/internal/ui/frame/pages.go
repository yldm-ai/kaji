package frame

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskscreens "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
)

// Pages is the page of each section in a wide window, apart from the studio's office, which is Kaji Studio's own.
type Pages struct {
	App    *state.AppState
	TestID string
	// ExplorerSheet reports whether the files open over the workspace instead of beside it (ExplorerSheet).
	ExplorerSheet func() bool
	// Details and Message are the workspace view's: nil shows every tool of it.
	Details, Message func() bool
}

func (p Pages) Render(cx *core.Scope) core.Node {
	app := p.App
	details := func() bool { return p.Details == nil || core.Untracked(cx, p.Details) }
	page := func(nav state.NavSection, build func(*core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return app.ActiveNav.Get() == nav }, Then: build}
	}
	return core.View{TestID: p.TestID,
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Home stands in for the workspace view while no workspace is selected (state.AppState.HomeShown).
			core.Show{When: app.HomeShown, Then: func(cx *core.Scope) core.Node { return deskscreens.HomeScreen(cx, app, details()) }},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return workspace.View{App: app, ExplorerSheet: p.ExplorerSheet, Details: p.Details, Message: p.Message}
			}},
			page(state.NavFleet, func(cx *core.Scope) core.Node { return screens.FleetScreen(cx, app) }),
			page(state.NavBotHub, func(cx *core.Scope) core.Node { return deskscreens.BotsScreen(cx, app) }),
			page(state.NavProjects, func(cx *core.Scope) core.Node { return screens.ProjectsScreen(cx, app, details()) }),
			page(state.NavAutomations, func(cx *core.Scope) core.Node { return screens.AutomationsScreen(cx, app) }),
			page(state.NavSettings, func(cx *core.Scope) core.Node { return screens.SettingsScreen(cx, app, !details()) }),
		},
	}
}

// ExplorerSheet reports whether a window has no room for the files beside the workspace, beside points of which the client's own bars and lists take. It reserves 300 points for the conversation and 280 for each side of a split. A temporary sheet must never replace the user's desktop preference.
func ExplorerSheet(cx *core.Scope, app *state.AppState, compact func() bool, beside func() core.Points) func() bool {
	explorerSheet := core.NewMemo(cx, func() bool {
		if compact() {
			return true
		}
		w := cx.Env().Window().Width
		if w <= 0 {
			return false
		}
		available := w - beside()
		if app.SplitPane.Get() != "" {
			return available < 2*280+256
		}
		return available < 300+256
	})
	var sheetMode, wideExplorer bool
	cx.Effect(func() {
		sheet := explorerSheet.Get()
		if sheet == sheetMode {
			return
		}
		sheetMode = sheet
		if sheet {
			wideExplorer = app.ExplorerOpen.GetUntracked()
			app.ExplorerOpen.Set(false)
		} else {
			app.ExplorerOpen.Set(wideExplorer)
		}
	})
	return explorerSheet.Get
}
