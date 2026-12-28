package workspace

import (
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// browserPicks lists what was picked in design mode with the numbers the page shows on it, a field for what to change in each, and the button that sends all of them as one message.
func browserPicks(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	picks := app.BrowserSelectedPicks.Get
	return core.View{
		TestID:    "browser-design-card",
		Style:     core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} },
		Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(264)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
					core.Each(picks, func(p state.BrowserElementPick) int { return p.Key }, func(cx *core.Scope, pick func() state.BrowserElementPick, index func() int) core.Node {
						return browserPickRow(cx, app, pick, index)
					}),
				}},
			}},
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd}, Children: []core.Node{
				motion.Action{
					TestID: "btn-browser-design-send",
					TextFunc: func() string {
						if n := len(picks()); n > 1 {
							return locales.BrowserDesignSendAll(cx, n)
						}
						return locales.BrowserDesignSend(cx)
					},
					Icon: lucide.Send, Variant: ui.ButtonPrimary, Size: ui.SizeSmall,
					OnPress: func() { app.SendBrowserPicks() },
				},
			}},
		},
	}
}

func browserPickRow(cx *core.Scope, app *state.AppState, pick func() state.BrowserElementPick, index func() int) core.Node {
	colors := ui.ColorsOf(cx)
	key := pick().Key
	name := func() string {
		p := pick()
		size := fmt.Sprintf("%.0f×%.0f", p.Rect.W, p.Rect.H)
		if p.Kind == state.BrowserPickArea {
			return locales.BrowserDesignArea(cx) + "  " + size + "  " + p.Selector
		}
		return "<" + p.Tag + ">  " + size + "  " + p.Selector
	}
	return core.View{
		TestID: "browser-design-pick-" + strconv.Itoa(key),
		Style:  core.Style{Gap: 4},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				core.View{
					Style:     core.Style{MinWidth: core.Pt(18), Height: core.Pt(18), Padding: core.Symmetric(0, 5), CornerRadius: 4, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
					Children:  []core.Node{theme.Textf(func() string { return strconv.Itoa(index() + 1) }, 11, ui.Semibold, colors.OnAccent)},
				},
				core.Text{
					ContentFunc: name, MaxLines: 1,
					Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
				},
				motion.IconButton{TestID: "browser-design-remove-" + strconv.Itoa(key), Icon: lucide.X, Size: 20, LabelFunc: func() string { return locales.BrowserClearCapture(cx) }, OnPress: func() { app.RemoveBrowserPick(key) }},
			}},
			motion.Input{
				TestID:          "browser-design-note-" + strconv.Itoa(key),
				Value:           func() string { return pick().Note },
				OnChange:        func(note string) { app.NoteBrowserPick(key, note) },
				PlaceholderFunc: func() string { return locales.BrowserDesignInstruction(cx) },
				LabelFunc:       func() string { return locales.BrowserDesignInstruction(cx) },
			},
		},
	}
}
