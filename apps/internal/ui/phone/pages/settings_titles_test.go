//go:build !js

package pages

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
)

// The connected accounts draw their list themselves. Its title stands where the titles of the other lists on the page do.
func TestPhoneSettingsTitlesStandInOneColumn(t *testing.T) {
	app, _ := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.SettingsSection.Set(state.SettingsIntegrations)
		s.Shell.DetailOpen.Set(true)
		return PhoneSettingsPage(cx, s, state.SettingsIntegrations)
	})
	tasks := app.Find("text:Task integrations").WindowFrame().Origin.X
	// This title has the inset inside its frame.
	if got, want := app.Find("text:Connected accounts").WindowFrame().Origin.X, tasks+phone.Inset; got != want {
		t.Errorf("the title of the accounts starts at %v and the next one at %v", got, want)
	}
}

// Every row of a card has a line of its own under it: two that share one look like one setting.
func TestPhoneDaemonSettingsAreDivided(t *testing.T) {
	app, _ := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.SettingsSection.Set(state.SettingsDaemon)
		s.Shell.DetailOpen.Set(true)
		return PhoneSettingsPage(cx, s, state.SettingsDaemon)
	})
	idle, warnings := app.Find("id:settings-item-daemon.agent-idle").WindowFrame(), app.Find("id:settings-item-daemon.resource-warnings").WindowFrame()
	if gap := warnings.Origin.Y - idle.Origin.Y - idle.Size.Height; gap != 1 {
		t.Errorf("%v points are between the two rows, want a hairline", gap)
	}
}
