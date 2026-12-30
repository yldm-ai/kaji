package shell

import (
	ade "github.com/yldm-ai/kaji/apps/internal/ui/desktop"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/studio/internal/studio"
)

// Client is Kaji Studio: the world, with the console of Kaji Desktop inside.
var Client = ade.Client{
	Client:       state.Client{Name: "studio", OwnReleases: true},
	Title:        "Kaji Studio",
	Limits:       core.WindowConstraints{MinWidth: 600},
	Theme:        theme.CampusTheme,
	Layout:       world,
	World:        true,
	CompanySetup: true,
}

// RootWithOptions starts Studio with its world and the embedded ADE console.
func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	return ade.RootWithOptions(cx, Client, opts)
}

type Root struct{ App *state.AppState }

func (r Root) Render(cx *core.Scope) core.Node {
	return ade.Root{Client: Client, App: r.App}
}

func world(cx *core.Scope, app *state.AppState) ade.Surface {
	j := newJourney(cx, app)
	// Desk tools can be opened from the world and dismissed without stopping work.
	journal := func(cx *core.Scope) core.Node {
		return core.View{TestID: "campus-desk", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
			return core.Style{Margin: core.Edges{Top: desktop.TitleBar(cx).Top}}
		}, Children: []core.Node{
			j.companion(cx), j.ribbon(cx),
			core.Show{When: j.hasGuide, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(12), Top: core.Pt(26)}, StyleFunc: func() core.Style { return core.Style{Width: core.Pt(j.guideWidth() - 24)} }, Children: []core.Node{j.nextGuide(cx, "desk-quest")}}
			}},
			ade.Console(cx, app, j.details.Get, j.message.Get, j.guideWidth),
			core.Show{When: func() bool { return j.current().nav == state.NavWorkspace }, Then: j.toolbelt},
		}}
	}
	mainContent := core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavStudio }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{officeScreen(cx, app, func() {
			j.entry = studio.LeaveOffice
			j.party.atlas.Set(false)
			j.setJournal(false)
			j.here.Set(state.NavHome)
			app.ActiveNav.Set(state.NavHome)
		})}}
	}, Else: func(cx *core.Scope) core.Node {
		return j.excursion(cx, func(cx *core.Scope) core.Node { return j.world(cx, journal) })
	}}

	return ade.Surface{Content: mainContent, Overlay: j.equipmentMenu(cx), OpenDesk: j.desk, BannerHeight: j.bannerHeight, Visible: j.journal.Get,
		Reveal: func() { j.speaking.Set(-1); j.setJournal(true) }}
}
