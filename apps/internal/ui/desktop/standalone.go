package desktop

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// openStudioApp has whatever leads to the office open Kaji Studio, for the clients whose window has none.
func openStudioApp(cx *core.Scope, app *state.AppState) {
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
}

func standalone(cx *core.Scope, app *state.AppState) Surface {
	openStudioApp(cx, app)
	visible := func() bool { return true }
	tools := newToolWindow(cx, app)
	return Surface{
		Content: core.Dynamic(func(cx *core.Scope) core.Node {
			current := tools.active.Get()
			return core.Untracked(cx, func() core.Node {
				picker := tools.menu(cx, app, current)
				if current == nil {
					return workbench(cx, app, visible, picker)
				}
				return tools.page(cx, app, current, picker)
			})
		}),
		BackgroundTasks: func() bool {
			current := tools.active.GetUntracked()
			return current != nil && current.BackgroundTasks
		},
		Overlay: core.Group{}, Visible: visible, Reveal: func() {
			if app.ActiveNav.GetUntracked() != state.NavSettings {
				tools.active.Set(nil)
			}
		},
		BannerHeight: func() core.Points { return barHeight(cx) - desktop.TitleBar(cx).Top },
		OpenDesk: func(nav state.NavSection) {
			if nav == state.NavStudio {
				app.OpenStudio()
				return
			}
			tools.active.Set(nil)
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
func workbench(cx *core.Scope, app *state.AppState, visible func() bool, picker core.Node) core.Node {
	// Settings has the list of its pages in the sidebar's place (screens.settingsColumn).
	sidebarShown := core.NewMemo(cx, func() bool {
		return !app.Shell.FocusMode.Get() && app.ActiveNav.Get() != state.NavSettings
	})
	width := core.NewPersisted(cx, "kaji.desktop.sidebar-width", core.Points(0), core.PersistOptions{})
	drag := core.NewSignal(cx, core.Points(0))
	limit := func(n core.Points) core.Points {
		window := cx.Env().Window().Width
		return max(sidebarWidth, min(n, 440, window*.34, window-(minWidth-sidebarWidth)))
	}
	listWidth := func() core.Points {
		if !app.DesktopTasksShown() {
			return sidebar.NavigationWidth
		}
		if n := drag.Get(); n != 0 {
			return limit(n)
		}
		if n := width.Get(); n != 0 {
			return limit(n)
		}
		return limit(min(316, cx.Env().Window().Width*.22))
	}
	sheet := explorerSheet(cx, app, func() core.Points {
		if sidebarShown.Get() {
			return listWidth()
		}
		return 0
	})
	columns := &core.Ref{}
	motion.Reflow(cx, columns, func() {
		sidebarShown.Get()
		app.DesktopTasksShown()
	})
	stretch := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}
	return core.View{TestID: "ade-console", Style: stretch, StyleFunc: theme.Filled(ui.ColorsOf(cx).Background), Children: []core.Node{
		titleBar(cx, app, picker),
		core.View{Ref: columns, Style: stretch.Merge(core.Style{Direction: core.Row}), Children: []core.Node{
			core.Show{When: sidebarShown.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(listWidth()), FlexShrink: core.NoShrink} }, Children: []core.Node{
					sidebar.View{App: app},
					core.Show{When: app.DesktopTasksShown, Then: func(cx *core.Scope) core.Node {
						var start core.Points
						colors := ui.ColorsOf(cx)
						return base.ResizeHandle{
							TestID: "workbench-resize", Axis: base.Horizontal, Edge: base.HandleTrailing, Thickness: 7,
							LabelFunc:     func() string { return locales.WorkspaceResizePanes(cx) },
							OnDragStart:   func() { start = core.Untracked(cx, listWidth) },
							OnDragMove:    func(dx core.Points) { drag.Set(limit(start + dx)) },
							OnDragEnd:     func(dx core.Points) { _ = width.Set(limit(start + dx)); drag.Set(0) },
							OnDoublePress: func() { _ = width.Set(0) },
							StyleOf: func(mode base.ResizeHandleState) core.Style {
								if mode != base.HandleIdle {
									return core.Style{Background: colors.Accent()}
								}
								return core.Style{}
							},
						}
					}},
				}}
			}},
			pages(cx, app, "workbench-page", sheet, visible, nil),
		}},
	}}
}
