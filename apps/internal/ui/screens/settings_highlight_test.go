//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// TestOpenedSettingStandsOut opens a setting whose switch is on: a rim shows over the whole row, lets the pointer through and goes again.
func TestOpenedSettingStandsOut(t *testing.T) {
	var app *state.AppState
	var on *core.Signal[bool]
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		app = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		on = core.NewSignal(cx, true)
		return core.View{Children: []core.Node{
			settingItem(cx, app, "general.language", motion.FormRow{Title: "Language"}),
			settingItem(cx, app, "general.enter-to-send", motion.FormRow{Title: "Press Enter to send", Control: motion.Switch{TestID: "send", Checked: on.Get, OnChange: on.Set}}),
		}}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	const rim = "id:settings-highlight"
	if ui.Exists(rim) {
		t.Fatal("a row stands out before one is opened")
	}
	ui.Post(func() { app.SettingsHighlight.Set("general.enter-to-send") })
	item := "id:settings-item-general.enter-to-send"
	ui.WaitFor(item+" >> "+rim, time.Second)
	if n := len(ui.Query(rim)); n != 1 {
		t.Fatalf("%d rows stand out", n)
	}
	v, row := ui.Find(rim), ui.Find(item)
	if v.Style.BorderWidth < 2 || v.Style.Background == 0 || v.WindowFrame() != row.WindowFrame() {
		t.Fatalf("the rim is %v wide at %v, over a row at %v", v.Style.BorderWidth, v.WindowFrame(), row.WindowFrame())
	}
	if last := row.Children[len(row.Children)-1]; last.ID != v.ID {
		t.Fatal("the row is drawn over its rim")
	}
	ui.Press("id:send")
	if on.GetUntracked() {
		t.Fatal("the rim keeps the pointer from the switch")
	}
	ui.Post(func() { app.SettingsHighlight.Set("") })
	ui.WaitForGone(rim, time.Second)
}

// TestHighlightEndsAfterLeavingSettings leaves Settings while the opened setting is still highlighted: when the user comes back it does not stand out any more, and the page does not scroll to it again.
func TestHighlightEndsAfterLeavingSettings(t *testing.T) {
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		app = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavSettings }, Then: func(cx *core.Scope) core.Node {
			scroll := &settingsScroll{scroll: &core.Ref{}, content: &core.Ref{}}
			settingsScrollKey.Provide(cx, scroll)
			return core.Scroll{Ref: scroll.scroll, Style: core.Style{Height: core.Pt(300)}, Children: []core.Node{
				core.View{Ref: scroll.content, Children: []core.Node{settingItem(cx, app, "general.enter-to-send", motion.FormRow{Title: "Press Enter to send"})}},
			}}
		}}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	const rim = "id:settings-highlight"
	ui.Post(func() { app.OpenSetting("general.enter-to-send") })
	ui.WaitFor(rim, time.Second)
	ui.Post(func() { app.ActiveNav.Set(state.NavWorkspace) })
	ui.Settle()
	ui.Advance(2 * time.Second)
	ui.Post(func() { app.ActiveNav.Set(state.NavSettings) })
	ui.Settle()
	if ui.Exists(rim) {
		t.Fatal("the setting opened before still stands out")
	}
}
