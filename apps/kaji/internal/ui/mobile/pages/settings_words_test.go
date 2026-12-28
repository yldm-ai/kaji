//go:build !js

package pages

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// A tap on the words of a setting flips its switch on a phone as well, and the switch is called what the words say.
func TestPhoneSettingWordsFlipTheirSwitch(t *testing.T) {
	app, s := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.SettingsSection.Set(state.SettingsGeneral)
		s.Shell.DetailOpen.Set(true)
		return PhoneSettingsPage(cx, s, state.SettingsGeneral)
	})
	const title = "text:Show the original with it"
	was := s.TranslateBoth.GetUntracked()
	app.Press(title)
	if s.TranslateBoth.GetUntracked() == was {
		t.Error("the words do not flip the switch")
	}
	app.Press("id:settings-translate-both")
	if s.TranslateBoth.GetUntracked() != was {
		t.Error("the switch does not flip once when it is tapped itself")
	}
	if got, want := app.Find("id:settings-translate-both").Props.Label, app.Find(title).Text; got != want {
		t.Errorf("the switch is called %q beside %q", got, want)
	}
}
