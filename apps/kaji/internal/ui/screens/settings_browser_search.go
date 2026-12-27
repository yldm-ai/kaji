package screens

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// browserSearchRow chooses where words typed into the browser's address bar go. It starts with nowhere, as they leave the computer.
func browserSearchRow(cx *core.Scope, app *state.AppState) core.Node {
	const own = "own"
	known := func(address string) bool {
		return address == "" || slices.ContainsFunc(state.SearchServices, func(s state.SearchService) bool { return s.URL == address })
	}
	// The field of the user's own service shows before it has an address.
	ownOpen := core.NewSignal(cx, !known(app.BrowserSearch.GetUntracked()))
	set := func(address string) { _ = app.BrowserSearch.Set(strings.TrimSpace(address)) }
	return core.Group{
		settingItem(cx, app, "general.browser-search", motion.FormRow{
			TitleFunc: func() string { return locales.SettingsBrowserSearch(cx) },
			Control: motion.Select[string]{
				TestID:    "settings-browser-search",
				LabelFunc: func() string { return locales.SettingsBrowserSearch(cx) },
				Value: func() string {
					if ownOpen.Get() {
						return own
					}
					return app.BrowserSearch.Get()
				},
				OnChange: func(v string) {
					ownOpen.Set(v == own)
					if v == own {
						v = ""
					}
					set(v)
				},
				OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Label: locales.SettingsBrowserSearchOff(cx)}}
					for _, s := range state.SearchServices {
						opts = append(opts, ui.Option[string]{TestID: "settings-browser-search-" + strings.ToLower(s.Name), Value: s.URL, Label: s.Name})
					}
					return append(opts, ui.Option[string]{TestID: "settings-browser-search-own", Value: own, Label: locales.SettingsBrowserSearchOwn(cx)})
				},
			},
		}),
		core.Show{When: ownOpen.Get, Then: func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SettingsBrowserSearchAddress(cx) },
				Control: core.View{StyleFunc: fieldWidth(cx, 260), Children: []core.Node{motion.Input{
					TestID:          "settings-browser-search-address",
					Value:           app.BrowserSearch.Get,
					OnChange:        set,
					NoAutoCorrect:   true,
					PlaceholderFunc: func() string { return "https://example.com/search?q=%s" },
					LabelFunc:       func() string { return locales.SettingsBrowserSearchAddress(cx) },
				}}},
			}
		}},
	}
}
