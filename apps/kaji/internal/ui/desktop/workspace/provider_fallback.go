package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// providerFallbackCallout shows over the conversation that the session automatically fell back to another provider after an error, and offers to switch back or dismiss.
func providerFallbackCallout(cx *core.Scope, app *state.AppState) core.Node {
	info := core.NewMemo(cx, app.SelectedSessionProviderFallback).Get
	return core.Show{When: func() bool { return info().FromProvider != "" }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
		headline := func() string {
			cur := info()
			return locales.ProviderFallbackBanner(cx, app.ModelTitle(cur.FromProvider, cur.FromModel), app.ModelTitle(cur.ToProvider, cur.ToModel))
		}
		return core.View{
			TestID: "provider-fallback-callout",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 6, Padding: core.Symmetric(4, 7)},
					Children: []core.Node{
						theme.Icon(lucide.ArrowRightLeft, 13, warning),
						core.View{
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
							Children: []core.Node{
								core.Text{
									ContentFunc: headline,
									MaxLines:    1,
									Style:       core.Style{FontSize: 12, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
									StyleFunc:   theme.Colored(colors.Text),
								},
								core.Show{When: func() bool { return info().Error != "" }, Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return info().Error },
										MaxLines:    1,
										Style:       core.Style{FontSize: 11, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
										StyleFunc:   theme.Colored(colors.Muted),
									}
								}},
							},
						},
					},
				},
				motion.Action{
					TestID:   "provider-fallback-restore",
					TextFunc: func() string { return locales.ProviderFallbackSwitchBack(cx) },
					Icon:     lucide.RotateCcw,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { app.RestoreProviderFallback(core.Untracked(cx, info)) },
				},
				motion.IconButton{
					TestID:    "provider-fallback-dismiss",
					Icon:      lucide.X,
					Size:      22,
					LabelFunc: func() string { return locales.ReviewDismiss(cx) },
					OnPress:   func() { app.DismissProviderFallback(core.Untracked(cx, info).SessionID) },
				},
			},
		}
	}}
}
