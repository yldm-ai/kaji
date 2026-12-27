package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskscreens "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/screens"
	desksidebar "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/sidebar"
	deskworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
)

// Console mounts the ADE tools either directly in a window or in Studio's desk.
func Console(cx *core.Scope, app *state.AppState, details, message func() bool, inset func() core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	sidebarShown := core.NewMemo(cx, func() bool {
		return app.DesktopTasksShown() && app.ActiveNav.Get() != state.NavSettings && app.ActiveNav.Get() != state.NavStudio
	})
	// Reserve 300 points for the conversation and 280 for each side of a split. A temporary sheet must never replace the user's desktop preference.
	explorerSheet := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		if w <= 0 {
			return false
		}
		available := w - 45 - 40
		if sidebarShown.Get() {
			available -= 244
		}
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
	motion.Reflow(cx, func() {
		sidebarShown.Get()
		app.Shell.FocusMode.Get()
		app.Shell.KeymapNotice.Get()
	})
	destinations := core.View{TestID: "journal-destination",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Home stands in for the workspace view while no workspace is selected (state.AppState.HomeShown).
			core.Show{When: app.HomeShown, Then: func(cx *core.Scope) core.Node {
				return deskscreens.HomeScreen(cx, app, details())
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return deskworkspace.View{App: app, ExplorerSheet: explorerSheet.Get, Details: details, Message: message}
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavFleet }, Then: func(cx *core.Scope) core.Node {
				return screens.FleetScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavBotHub }, Then: func(cx *core.Scope) core.Node {
				return deskscreens.BotsScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavProjects }, Then: func(cx *core.Scope) core.Node {
				return screens.ProjectsScreen(cx, app, details())
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavAutomations }, Then: func(cx *core.Scope) core.Node {
				return screens.AutomationsScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return screens.SettingsScreen(cx, app, !details())
			}},
		},
	}
	return core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Overflow: core.Hidden}, StyleFunc: func() core.Style {
		return core.Style{Margin: core.Edges{Left: inset()}, Background: colors.Background()}
	}, Children: []core.Node{
		motion.QuietSky(colors.Accent), core.Show{When: func() bool { return details() || sidebarShown.Get() }, Then: func(cx *core.Scope) core.Node { return desksidebar.ToolStripe(cx, app) }},
		// Task history is optional. The signal house has its own navigation.
		core.Show{
			When: sidebarShown.Get,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Width: core.Pt(244), FlexShrink: core.NoShrink},
					Children: []core.Node{
						desksidebar.View{App: app, WithStripe: true},
					},
				}
			},
		},

		destinations,
	}}
}
