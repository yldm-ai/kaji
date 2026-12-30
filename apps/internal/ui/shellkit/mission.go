package shellkit

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Plain reports whether the sheets of app name themselves in a line of text, as everywhere but in Kaji Studio's world.
func Plain(cx *core.Scope, app *state.AppState) bool {
	flat := motion.Flat.Use(cx)
	return app.Workbench() || flat != nil && flat()
}

// Heading is what a full-screen sheet of app says at its top: Kaji Studio's MissionHeading, or in the other clients a line of text, since the sheet's title names it already.
func Heading(cx *core.Scope, app *state.AppState, id string, icon func() *core.SVG, title, objective func() string) core.Node {
	if Plain(cx, app) {
		return core.Text{TestID: id, ContentFunc: objective, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}
	}
	return MissionHeading(id, icon, title, objective)
}

// MissionHeading keeps the host or current objective in view in full-screen sheets.
func MissionHeading(id string, icon func() *core.SVG, title, objective func() string) core.Node {
	gold := func() core.Color { return core.RGB(0xffda8e) }
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Symmetric(10, 14), CornerRadius: 16, Background: core.RGB(0x112943), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.All(8), CornerRadius: 20, BorderWidth: 1, BorderColor: gold(), Background: core.RGB(0x254261)}, Children: []core.Node{theme.Icon(icon, 18, gold)}},
		core.View{Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
			core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: gold()}},
			core.Text{ContentFunc: objective, MaxLines: 1, Style: core.Style{FontSize: 12, Color: core.RGB(0xbeefea)}},
		}},
	}}
}
