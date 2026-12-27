//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// TestSettingsTitleFollowsTheLanguage changes the language while a page of Settings shows: its title follows, as the rest of the page does.
func TestSettingsTitleFollowsTheLanguage(t *testing.T) {
	var app *state.AppState
	var language *core.Signal[string]
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		language = core.NewSignal(cx, "en")
		cx.Effect(func() { cx.SetLocale(language.Get()) })
		app = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		app.SettingsSection.Set(state.SettingsGeneral)
		return SettingsScreen(cx, app, false)
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	const title = "id:sigil-" + state.SettingsGeneral + " >> text:"
	ui.WaitFor(title+"General", time.Second)
	ui.Post(func() { language.Set("zh-Hans") })
	ui.WaitFor(title+"通用", time.Second)
}
