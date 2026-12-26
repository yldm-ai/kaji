// Package ide is Kaji Desktop: the frame (ui/frame) filled as an editor's window is, with the projects and their sessions at the left, the conversation in the middle, files, diffs and other tools beside it and terminals below. It never mounts the 3D world, which is Kaji Studio's (ui/shell). The two know nothing of each other.
package ide

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/frame"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

const sidebarWidth core.Points = 264

// Client is Kaji Desktop in the frame it shares with Kaji Studio.
var Client = frame.Client{Name: "Kaji Desktop", Theme: theme.DesktopTheme, Flat: true, TitleBar: true, Mount: mount}

// RootWithOptions builds the app root for both the executable and UI tests.
func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	opts.Workbench = true
	return frame.RootWithOptions(cx, opts, Client)
}

func mount(cx *core.Scope, app *state.AppState, compact func() bool) frame.Layout {
	// A narrow window shows the phone's pages, whose root tabs are all NavStudio, and starts on what waits for the user. A wide one goes back to where it was.
	before := state.NavHome
	cx.Effect(func() {
		narrow, nav := compact(), app.ActiveNav.Get()
		cx.Untrack(func() {
			switch {
			case narrow && nav == state.NavHome:
				before = nav
				app.Shell.SelectMobileTab(state.MobileTabControl)
			case !narrow && nav == state.NavStudio:
				// Nor does a link or a notification of the studio lead to its office here.
				app.ActiveNav.Set(before)
			case !narrow:
				before = nav
				app.KeepToolsBeside()
			}
		})
	})
	return frame.Layout{
		Content:  func(cx *core.Scope) func(*core.Scope) core.Node { return content(cx, app, compact) },
		OpenDesk: app.ActiveNav.Set,
		Overlay:  core.Group{},
		Bar:      ui.ColorsOf(cx).Inset,
	}
}

func content(cx *core.Scope, app *state.AppState, compact func() bool) func(*core.Scope) core.Node {
	// Settings has the list of its pages in the sidebar's place (screens.settingsColumn).
	sidebarShown := core.NewMemo(cx, func() bool {
		return !compact() && app.SidebarOpen.Get() && !app.Shell.FocusMode.Get() && app.ActiveNav.Get() != state.NavSettings
	})
	explorerSheet := frame.ExplorerSheet(cx, app, compact, func() core.Points {
		if sidebarShown.Get() {
			return sidebarWidth + 40
		}
		return 40
	})
	motion.Reflow(cx, func() { sidebarShown.Get() })
	stretch := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}
	return func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{TestID: "workbench", Style: stretch, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
			titleBar(cx, app),
			core.View{Style: stretch.Merge(core.Style{Direction: core.Row}), Children: []core.Node{
				core.Show{When: sidebarShown.Get, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Width: core.Pt(sidebarWidth), FlexShrink: core.NoShrink}, Children: []core.Node{sidebar.View{App: app}}}
				}},
				frame.Pages{App: app, TestID: "workbench-page", ExplorerSheet: explorerSheet},
			}},
		}}
	}
}
