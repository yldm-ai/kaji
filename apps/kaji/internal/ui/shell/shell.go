// Package shell is Kaji Studio: the frame (ui/frame) filled with the 3D world, whose desks open the tools.
package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskscreens "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/screens"
	desksidebar "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/frame"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// Client is Kaji Studio in the frame it shares with Kaji Desktop.
var Client = frame.Client{Theme: theme.CampusTheme, Mount: mount}

// RootWithOptions builds the adapted app root for both the executable and UI tests.
func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	return Root{App: frame.RootWithOptions(cx, opts, Client).App}
}

// Root is Kaji Studio over an app state the caller made.
type Root struct{ App *state.AppState }

func (r Root) Render(*core.Scope) core.Node { return frame.Root{App: r.App, Client: Client} }

func mount(cx *core.Scope, app *state.AppState, compact func() bool) frame.Layout {
	j := newJourney(cx, app)
	// A phone and a window that opens as narrow as one land in the control room, and a window narrowed later shows it in the world's place until it is wide again.
	touch := cx.Env().Idiom() == core.IdiomPhone || cx.Env().Idiom() == core.IdiomTablet
	opening, narrow := true, false
	office := false               // the window was narrowed in the company office
	var worldNav state.NavSection // the district the control room took the place of
	cx.Effect(func() {
		compact := compact()
		cx.Untrack(func() {
			if compact && !narrow {
				office = !opening && app.ActiveNav.Get() == state.NavStudio
			}
			switch {
			case compact && touch && (opening || app.ActiveNav.Get() == state.NavHome):
				// The page the last launch ended on is not where the next one starts: what waits for the user is.
				app.Shell.SelectMobileTab(state.MobileTabControl)
			case compact && !touch && (!j.journal.Get() && app.ActiveNav.Get() != state.NavStudio || opening && app.ActiveNav.Get() == state.NavHome):
				worldNav = app.ActiveNav.Get()
				app.Shell.SelectMobileTab(state.MobileTabControl)
			case !compact && worldNav != "":
				if app.ActiveNav.Get() == state.NavStudio {
					j.fromControlRoom = true
					app.ActiveNav.Set(worldNav)
				}
				worldNav = ""
			case !compact && narrow && !office && app.ActiveNav.Get() == state.NavStudio && app.Shell.StaffID.Get() == "" && !app.Shell.MoreDetailOpen.Get():
				// Every root tab of a narrow window is NavStudio; a wide one has Home.
				app.ActiveNav.Set(state.NavHome)
			}
			opening, narrow = false, compact
		})
	})
	return frame.Layout{
		Content: func(cx *core.Scope) func(*core.Scope) core.Node { return j.content(cx, compact) },
		Reveal: func() {
			j.speaking.Set(-1)
			j.setJournal(true)
		},
		Tools:    j.journal.Get,
		OpenDesk: j.desk,
		Overlay:  core.Func(j.equipmentMenu),
		Bar:      func() core.Color { return ocean },
	}
}

// content is the wide window: the world, the tools over it, or the company's office.
func (j *journey) content(cx *core.Scope, compact func() bool) func(*core.Scope) core.Node {
	app, colors := j.app, ui.ColorsOf(cx)
	sidebarShown := core.NewMemo(cx, func() bool {
		return !compact() && app.DesktopTasksShown() && app.ActiveNav.Get() != state.NavSettings && app.ActiveNav.Get() != state.NavStudio
	})
	explorerSheet := frame.ExplorerSheet(cx, app, compact, func() core.Points {
		if sidebarShown.Get() {
			return 45 + 40 + 244
		}
		return 45 + 40
	})
	motion.Reflow(cx, func() {
		sidebarShown.Get()
		app.Shell.FocusMode.Get()
		app.Shell.KeymapNotice.Get()
	})
	destinations := frame.Pages{App: app, TestID: "journal-destination", ExplorerSheet: explorerSheet, Details: j.details.Get, Message: j.message.Get}
	// Desk tools can be opened from the world and dismissed without stopping work.
	journal := func(cx *core.Scope) core.Node {
		return core.View{TestID: "campus-desk", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
			return core.Style{Margin: core.Edges{Top: desktop.TitleBar(cx).Top}}
		}, Children: []core.Node{
			j.companion(cx), j.ribbon(cx),
			core.Show{When: j.hasGuide, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(12), Top: core.Pt(26)}, StyleFunc: func() core.Style { return core.Style{Width: core.Pt(j.guideWidth() - 24)} }, Children: []core.Node{j.nextGuide(cx, "desk-quest")}}
			}},
			core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Overflow: core.Hidden}, StyleFunc: func() core.Style {
				return core.Style{Margin: core.Edges{Left: j.guideWidth()}, Background: colors.Background()}
			}, Children: []core.Node{
				motion.QuietSky(colors.Accent), core.Show{When: func() bool { return !compact() && (j.details.Get() || sidebarShown.Get()) }, Then: func(cx *core.Scope) core.Node { return desksidebar.ToolStripe(cx, app) }},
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
			}},
			core.Show{When: func() bool { return j.current().nav == state.NavWorkspace }, Then: j.toolbelt},
		}}
	}
	return func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavStudio }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{deskscreens.StudioScreen(cx, app, func() {
				j.entry = studio.LeaveOffice
				j.party.atlas.Set(false)
				j.setJournal(false)
				j.here.Set(state.NavHome)
				app.ActiveNav.Set(state.NavHome)
			})}}
		}, Else: func(cx *core.Scope) core.Node {
			return j.excursion(cx, func(cx *core.Scope) core.Node { return j.world(cx, journal) })
		}}
	}
}
