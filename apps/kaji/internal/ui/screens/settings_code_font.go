package screens

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// HasCodeFonts reports whether the system tells its fonts to an app (tracked), as a computer's does and a phone's or a browser does not.
func HasCodeFonts(cx *core.Scope) bool {
	return cx.Env().Desktop() && cx.Env().OS() != core.OSWeb
}

// interfaceFontRow chooses the font of the interface among this computer's.
func interfaceFontRow(cx *core.Scope, app *state.AppState) core.Node {
	return fontRow(cx, app, "interface-font", func() string { return locales.SettingsInterfaceFont(cx) }, locales.InterfaceFontSystem, app.InterfaceFont, state.InterfaceFonts)
}

// codeFontRow chooses the font of code among this computer's monospaced ones.
func codeFontRow(cx *core.Scope, app *state.AppState) core.Node {
	return fontRow(cx, app, "code-font", func() string { return locales.SettingsCodeFont(cx) }, locales.TerminalFontSystem, app.CodeFont, state.MonospacedFonts)
}

// fontRow chooses a font among the installed ones; system names the choice of none of them.
func fontRow(cx *core.Scope, app *state.AppState, id string, title func() string, system func(*core.Scope) string, font *core.Persisted[string], installed func() []string) core.Node {
	if !HasCodeFonts(cx) {
		return nil
	}
	fonts := core.NewSignalFunc(cx, []string(nil), slices.Equal)
	go func() {
		names := installed()
		cx.Post(func() { fonts.Set(names) })
	}()
	return settingItem(cx, app, "appearance."+id, motion.FormRow{
		TitleFunc: title,
		Control: motion.Select[string]{
			TestID:     "settings-" + id,
			Searchable: true,
			Value:      font.Get,
			OnChange:   func(v string) { _ = font.Set(v) },
			OptionsFunc: func() []ui.Option[string] {
				opts := []ui.Option[string]{{Label: system(cx)}}
				names := fonts.Get()
				// A chosen font stays in the list when it is not installed any more, or not listed yet.
				if chosen := font.Get(); chosen != "" && !slices.Contains(names, chosen) {
					opts = append(opts, ui.Option[string]{Value: chosen, Label: chosen})
				}
				for _, name := range names {
					opts = append(opts, ui.Option[string]{Value: name, Label: name})
				}
				return opts
			},
		},
	})
}
