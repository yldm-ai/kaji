package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// translationDialog shows a selected text and, under it, its translation.
func translationDialog(cx *core.Scope, app *state.AppState) core.Node {
	if s := sheetViews.Use(cx); s != nil {
		return s.Translation(cx, app)
	}
	colors := ui.ColorsOf(cx)
	passage := func() state.Passage {
		if p := app.Translations.Passage(); p != nil {
			return *p
		}
		return state.Passage{}
	}
	return motion.Dialog{
		TestID: "translation-dialog",
		Open:   func() bool { return app.Translations.Passage() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.Translations.ClosePassage()
			}
		},
		TitleFunc: func() string { return locales.TranslatePassageTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(560), core.Pt(600)),
		Children: []core.Node{
			ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(420)}, Children: []core.Node{core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				core.View{TestID: "translation-source", Style: core.Style{Opacity: core.Alpha(0.7)}, Children: []core.Node{
					reading.Text(cx, app, ui.TextView{MarkdownFunc: func() string { return passage().Source }, Selectable: true}),
				}},
				core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }},
				core.Show{When: func() bool { return passage().Text != "" }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "translation-text", Children: []core.Node{
						reading.Text(cx, app, ui.TextView{MarkdownFunc: func() string { return passage().Text }, Selectable: true}),
					}}
				}, Else: func(cx *core.Scope) core.Node {
					return core.View{TestID: "translation-running", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
						ui.Spinner{Size: 12, LineWidth: 2, Tint: colors.Muted},
						theme.Textf(func() string { return locales.TranslateRunning(cx) }, 12, ui.Regular, colors.Muted),
					}}
				}},
			}}}},
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd}, Children: []core.Node{motion.Action{
				TestID: "translation-copy", Icon: lucide.Copy, TextFunc: func() string { return locales.ActionCopy(cx) }, Variant: ui.ButtonOutline,
				Disabled: func() bool { return passage().Text == "" },
				OnPress: func() {
					cx.SetClipboard(core.Untracked(cx, passage).Text)
					app.Translations.ClosePassage()
				},
			}}},
		},
	}
}
