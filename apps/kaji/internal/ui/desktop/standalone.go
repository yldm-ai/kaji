package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

func standalone(cx *core.Scope, app *state.AppState) Surface {
	// The office is in Studio's window: a link to it, or a previous release that was left in it, does not lead there.
	before := state.NavHome
	cx.Effect(func() {
		nav := app.ActiveNav.Get()
		cx.Untrack(func() {
			if nav == state.NavStudio {
				app.ActiveNav.Set(before)
				return
			}
			before = nav
		})
	})
	app.Shell.LaunchStudio = app.StudioApp.Launch
	visible := func() bool { return true }
	return Surface{
		Content: workbench(cx, app, visible),
		Overlay: core.Group{}, Visible: visible, Reveal: func() {},
		BannerHeight: func() core.Points { return barHeight(cx) - desktop.TitleBar(cx).Top },
		OpenDesk: func(nav state.NavSection) {
			if nav == state.NavStudio {
				app.OpenStudio()
				return
			}
			if nav == state.NavWorkspace && app.SelectedWorkspaceID.GetUntracked() == "" {
				for _, w := range app.Workspaces.GetUntracked() {
					if !w.Archived {
						app.SelectWorkspace(w.ID)
						return
					}
				}
				app.NewWorkspaceOpen.Set(true)
				return
			}
			app.ActiveNav.Set(nav)
		},
	}
}

const sidebarWidth core.Points = 248

// workbench fills Kaji Desktop's window as an editor's: the projects and their sessions at the left, the conversation in the middle, files, diffs and other tools beside it and terminals below.
func workbench(cx *core.Scope, app *state.AppState, visible func() bool) core.Node {
	// Settings has the list of its pages in the sidebar's place (screens.settingsColumn).
	sidebarShown := core.NewMemo(cx, func() bool {
		return !app.Shell.FocusMode.Get() && app.ActiveNav.Get() != state.NavSettings
	})
	listWidth := func() core.Points {
		if !app.DesktopTasksShown() {
			return sidebar.NavigationWidth
		}
		return min(316, max(sidebarWidth, cx.Env().Window().Width*0.22))
	}
	sheet := explorerSheet(cx, app, func() core.Points {
		if sidebarShown.Get() {
			return listWidth()
		}
		return 0
	})
	motion.Reflow(cx, func() {
		sidebarShown.Get()
		app.DesktopTasksShown()
	})
	stretch := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}
	return core.View{TestID: "ade-console", Style: stretch, StyleFunc: theme.Filled(ui.ColorsOf(cx).Background), Children: []core.Node{
		titleBar(cx, app),
		core.View{Style: stretch.Merge(core.Style{Direction: core.Row}), Children: []core.Node{
			core.Show{When: sidebarShown.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(listWidth()), FlexShrink: core.NoShrink} }, Children: []core.Node{sidebar.View{App: app}}}
			}},
			pages(cx, app, "workbench-page", sheet, visible, nil),
		}},
	}}
}
