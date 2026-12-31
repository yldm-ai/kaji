//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
)

// The smallest window of Kaji Studio leaves a page 300 points beside the sidebar.
const narrowWindow, narrowPage = 600, 300

// The input of a project's settings lay over the row's title there.
func TestAnInputLeavesRoomForItsTitle(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(narrowPage)}, Children: []core.Node{motion.FormRow{TestID: "row", Title: "Name", Control: core.View{TestID: "field", StyleFunc: fieldWidth(cx, 260), Children: []core.Node{motion.Input{Value: func() string { return "calendar" }}}}}}}
	}, nsgotest.Size(narrowWindow, 700), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	title, field := app.Find("id:row >> text:Name").WindowFrame(), app.Find("id:field").WindowFrame()
	if title.Size.Width < 30 || title.Origin.X+title.Size.Width > field.Origin.X || field.Origin.X+field.Size.Width > narrowPage {
		t.Errorf("the title is at %+v and the field at %+v", title, field)
	}
}

// The buttons of the team page lay over the sidebar's button there.
func TestAPagesButtonsLeaveTheSidebarButtonFree(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{Style: core.Style{Width: core.Pt(narrowPage)}, Children: []core.Node{deskHeader(cx, s, core.View{TestID: "buttons", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.View{TestID: "import", Style: core.Style{Width: core.Pt(190), Height: core.Pt(26)}},
			core.View{TestID: "create", Style: core.Style{Width: core.Pt(140), Height: core.Pt(26)}},
		}})}}
	}, nsgotest.Size(narrowWindow, 700), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	toggle, buttons := app.Find("id:btn-toggle-sidebar").WindowFrame(), app.Find("id:buttons").WindowFrame()
	if toggle.Origin.X+toggle.Size.Width > buttons.Origin.X && toggle.Origin.Y+toggle.Size.Height > buttons.Origin.Y {
		t.Errorf("the buttons at %+v lie over the sidebar's button at %+v", buttons, toggle)
	}
	if f := app.Find("id:create").WindowFrame(); f.Origin.X+f.Size.Width > narrowPage {
		t.Errorf("the last button reaches out of the page: %+v", f)
	}
}

// The tabs of the projects reached out of the page on both sides there.
func TestAPagesTabsStayInThePage(t *testing.T) {
	names := []string{"Projects of this computer", "Cleaning up", "Archived"}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		options := func() []ui.Option[string] {
			var out []ui.Option[string]
			for _, n := range names {
				out = append(out, ui.Option[string]{Value: n, Label: n})
			}
			return out
		}
		return core.View{Style: core.Style{Width: core.Pt(narrowPage)}, Children: []core.Node{screenTabs(cx, "tabs", options, core.NewSignal(cx, names[0]), nil)}}
	}, nsgotest.Size(narrowWindow, 700), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	for _, n := range names {
		if f := app.Find("id:tabs >> text:" + n).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > narrowPage {
			t.Errorf("%s reaches from %v to %v", n, f.Origin.X, f.Origin.X+f.Size.Width)
		}
	}
}
