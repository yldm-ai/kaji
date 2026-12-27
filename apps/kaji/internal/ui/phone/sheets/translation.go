package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// TranslationSheet shows a selected text and, under it, its translation.
func TranslationSheet(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	passage := func() state.Passage {
		if p := app.Translations.Passage(); p != nil {
			return *p
		}
		return state.Passage{}
	}
	return phone.Sheet{TestID: "translation-dialog", Open: func() bool { return app.Translations.Passage() != nil }, OnClose: app.Translations.ClosePassage, Title: func() string { return locales.TranslatePassageTitle(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 6, Bottom: 14}, Gap: 14}, Children: []core.Node{
			core.View{TestID: "translation-source", Style: core.Style{Opacity: core.Alpha(0.7)}, Children: []core.Node{reviewui.PhoneText(cx, app, func() string { return passage().Source }, false, true, nil)}},
			core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }},
			core.Show{When: func() bool { return passage().Text != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "translation-text", Children: []core.Node{reviewui.PhoneText(cx, app, func() string { return passage().Text }, false, true, nil)}}
			}, Else: func(cx *core.Scope) core.Node {
				return phone.Label(func() string { return locales.TranslateRunning(cx) }, phone.TypeMeta, colors.Muted, 1)
			}},
			phone.Button{TestID: "translation-copy", Icon: lucide.Copy, Text: func() string { return locales.ActionCopy(cx) }, Disabled: func() bool { return passage().Text == "" }, OnPress: func() {
				cx.SetClipboard(core.Untracked(cx, passage).Text)
				cx.PlayHaptic(core.HapticLight)
				app.Translations.ClosePassage()
			}},
		}},
	}}
}
