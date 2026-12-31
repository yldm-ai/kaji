package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	deskscreens "github.com/yldm-ai/kaji/apps/internal/ui/desktop/screens"
	desksidebar "github.com/yldm-ai/kaji/apps/internal/ui/desktop/sidebar"
	deskworkspace "github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Console mounts the ADE tools in Studio's desk. Kaji Desktop lays the same pages out as an editor does (standalone).
func Console(cx *core.Scope, app *state.AppState, details, message func() bool, inset func() core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	sidebarShown := core.NewMemo(cx, func() bool {
		return app.DesktopTasksShown() && app.ActiveNav.Get() != state.NavSettings && app.ActiveNav.Get() != state.NavStudio
	})
	sheet := explorerSheet(cx, app, func() core.Points {
		if sidebarShown.Get() {
			return 45 + 40 + 244
		}
		return 45 + 40
	})
	desk := &core.Ref{}
	motion.Reflow(cx, desk, func() {
		sidebarShown.Get()
		app.Shell.FocusMode.Get()
	})
	return core.View{Ref: desk, Style: core.Style{Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Overflow: core.Hidden}, StyleFunc: func() core.Style {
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

		pages(cx, app, "journal-destination", sheet, details, message),
	}}
}

// pages is the page of each destination, apart from the office, which is Studio's own. sheet reports whether the files open over the workspace instead of beside it.
func pages(cx *core.Scope, app *state.AppState, testID string, sheet, details, message func() bool) core.Node {
	unreached := core.NewMemo(cx, app.Home.Unreached)
	// listed is a page about what the computer has. Until the computer answers for the first time it says so, not that there is nothing.
	listed := func(title func(*core.Scope) string, page func(*core.Scope) core.Node) func(*core.Scope) core.Node {
		return func(cx *core.Scope) core.Node {
			return core.Show{When: unreached.Get, Then: func(cx *core.Scope) core.Node { return unreachedPage(cx, app, title) }, Else: page}
		}
	}
	return core.View{TestID: testID, Ref: &app.Shell.Parts.Page.View,
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Home stands in for the workspace view while no workspace is selected (state.AppState.HomeShown).
			core.Show{When: app.HomeShown, Then: listed(locales.NavHome, func(cx *core.Scope) core.Node {
				return deskscreens.HomeScreen(cx, app, details())
			})},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return deskworkspace.View{App: app, ExplorerSheet: sheet, Details: details, Message: message}
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavFleet }, Then: listed(locales.NavFleet, func(cx *core.Scope) core.Node {
				return screens.FleetScreen(cx, app)
			})},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavBotHub }, Then: listed(locales.PhoneTeam, func(cx *core.Scope) core.Node {
				return deskscreens.BotsScreen(cx, app)
			})},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavProjects }, Then: listed(locales.NavProjects, func(cx *core.Scope) core.Node {
				return screens.ProjectsScreen(cx, app, details())
			})},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavPulls }, Then: func(cx *core.Scope) core.Node {
				return deskscreens.PullRequestsScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavTasks }, Then: func(cx *core.Scope) core.Node {
				return deskscreens.TaskBoardScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavAutomations }, Then: listed(locales.NavAutomations, func(cx *core.Scope) core.Node {
				return screens.AutomationsScreen(cx, app)
			})},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return screens.SettingsScreen(cx, app, !details())
			}},
		},
	}
}

// unreachedPage stands in for a page whose lists nobody could read yet.
func unreachedPage(cx *core.Scope, app *state.AppState, title func(*core.Scope) string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "page-unreached", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
		screens.ScreenHeader(cx, app, lucide.Unplug, func() string { return title(cx) }, nil),
		core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10, Padding: core.All(24)}, Children: []core.Node{
			theme.Icon(lucide.Unplug, 22, colors.Faint),
			core.Text{ContentFunc: func() string { return locales.PullsNotConnected(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: ui.Medium, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Action{TestID: "page-unreached-remedy", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
				TextFunc: func() string { label, _ := shellkit.ConnRemedy(cx, app); return label },
				OnPress: func() {
					var run func()
					cx.Untrack(func() { _, run = shellkit.ConnRemedy(cx, app) })
					run()
				}},
		}},
	}}
}

// Destination shows a full workspace or settings page reached from a focused client.
func Destination(cx *core.Scope, app *state.AppState) core.Node {
	sheet := explorerSheet(cx, app, func() core.Points { return 0 })
	return pages(cx, app, "focus-destination", sheet, func() bool { return false }, nil)
}

// explorerSheet reports whether the window has no room for the files beside the workspace, next to the points that taken says its own bars and lists use. It reserves 300 points for the conversation and 280 for each side of a split. A temporary sheet must never replace the user's desktop preference.
func explorerSheet(cx *core.Scope, app *state.AppState, taken func() core.Points) func() bool {
	shown := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		if w <= 0 {
			return false
		}
		available := w - taken()
		if app.SplitPane.Get() != "" {
			return available < 2*280+256
		}
		return available < 300+256
	})
	var sheetMode, wideExplorer bool
	cx.Effect(func() {
		sheet := shown.Get()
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
	return shown.Get
}
