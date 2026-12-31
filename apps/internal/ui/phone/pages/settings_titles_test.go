//go:build !js

package pages

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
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

// The controls of a row that a condition shows stand under its text when they are several, as they do without one. They covered the text at its side.
func TestPhoneSettingsControlsOfAConditionStandUnderTheText(t *testing.T) {
	var shown *core.Signal[bool]
	app, _ := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		shown = core.NewSignal(cx, true)
		icon := func(id string) core.Node {
			return motion.IconButton{TestID: id, Icon: lucide.Pencil, Label: id}
		}
		row := func(id string, controls ...core.Node) core.Node {
			return settingsFormRow(cx, s, motion.FormRow{TestID: id, Title: id, Detail: "The connection closed because the first line that it answered was not one of the protocol.", Control: core.Show{When: shown.Get, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: controls}
			}}})
		}
		return core.Group{row("many", motion.Action{TestID: "test", Text: "Test"}, icon("edit"), icon("delete"), motion.Switch{TestID: "on", Label: "on", Checked: shown.Get, OnChange: func(bool) {}}), row("two", icon("change"), icon("remove"))}
	})
	bottom := func(sel string) core.Points {
		f := app.Find(sel).WindowFrame()
		return f.Origin.Y + f.Size.Height
	}
	const detail = " >> text:/^The connection/"
	for _, id := range []string{"test", "edit", "delete", "on"} {
		if top := app.Find("id:" + id).WindowFrame().Origin.Y; top < bottom("id:many"+detail) {
			t.Errorf("%s begins at %v, beside the text that ends at %v", id, top, bottom("id:many"+detail))
		}
	}
	if top := app.Find("id:change").WindowFrame().Origin.Y; top > bottom("id:two"+detail) {
		t.Error("two icons that have room beside the text stand under it")
	}
	high := app.Find("id:many").WindowFrame().Size.Height
	shown.Set(false)
	app.Settle()
	if left := app.Find("id:many").WindowFrame().Size.Height; left > high-30 {
		t.Errorf("without its controls the row is %v high, and with them %v", left, high)
	}
}
