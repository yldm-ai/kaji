//go:build !js

package desktop

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/studioapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestStudioIsOfferedOnMacOSOnly opens Kaji on each system: nothing names Kaji Studio where it does not exist, and its missions open in Kaji there.
func TestStudioIsOfferedOnMacOSOnly(t *testing.T) {
	for system, offered := range map[core.OS]bool{core.OSMacOS: true, core.OSLinux: false, core.OSWindows: false, core.OSWeb: false} {
		t.Run(string(system), func(t *testing.T) {
			var a *state.AppState
			view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				return Root{Client: ADE, App: a}
			}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: system, Idiom: core.IdiomDesktop}),
				nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
			view.OpenURL = func(string) bool { return true }
			view.Settle()
			shows := func(what, selector string) {
				t.Helper()
				if view.Exists(selector) != offered {
					t.Errorf("%s offers Kaji Studio: %t, want %t", what, !offered, offered)
				}
			}
			shows("the sidebar", "id:nav-studio")
			view.Post(func() { a.CommandOpen.Set(true) })
			view.WaitFor("id:command-center-palette", 3*time.Second)
			view.Type("id:command-center-palette >> role:textbox", "CEO Studio")
			view.Settle()
			shows("the command center", "id:command-center-palette >> role:option >> text:CEO Studio")
			view.Post(func() { a.CommandOpen.Set(false); a.OpenSetting("appearance.tools") })
			view.Settle()
			view.Press("id:settings-tools")
			view.Settle()
			shows("the list of tools", "id:tool-check-studio")
			shows("Settings", "id:settings-nav-"+state.SettingsStudio)
			view.Post(func() { a.OpenSetting("studio.seats") })
			view.Settle()
			shows("a link to a setting", "id:settings-page-"+state.SettingsStudio)
			view.Post(func() { a.CommandOpen.Set(true) })
			view.WaitFor("id:command-center-palette", 3*time.Second)
			view.Type("id:command-center-palette >> role:textbox", ",Swarm members")
			view.Settle()
			shows("the search in Settings", "id:command-center-palette >> role:option >> text:Swarm members")
			view.Post(func() { a.CommandOpen.Set(false) })
			view.Settle()

			mission := protocol.BotItem{ID: "m1", BotID: "lead", Studio: &protocol.StudioMission{}}
			for what, open := range map[string]func(){
				"a notification": func() { a.OpenNotificationTarget("studio:m1", nil) },
				"a row":          func() { a.Control.Open(state.ControlRow{Owner: state.ControlMission, Mission: mission}) },
			} {
				before := len(view.OpenedURLs)
				var nav state.NavSection
				var bot string
				view.Post(func() {
					a.Bots.StudioItems.Set([]protocol.BotItem{mission})
					a.Bots.SelectBot("")
					a.ActiveNav.Set(state.NavProjects)
					open()
					nav, bot = a.ActiveNav.GetUntracked(), a.Bots.SelectedBotID.GetUntracked()
				})
				view.Settle()
				opened := view.OpenedURLs[before:]
				if offered && (len(opened) != 1 || opened[0] != studioapp.URL || nav != state.NavProjects) {
					t.Errorf("%s of a mission opened %v and left Kaji at %q", what, opened, nav)
				}
				if !offered && (len(opened) != 0 || nav != state.NavBotHub || bot != "lead" || a.Bots.ActiveTab.GetUntracked() != state.BotTabItems) {
					t.Errorf("%s of a mission opened %v, page %q, bot %q, tab %q", what, opened, nav, bot, a.Bots.ActiveTab.GetUntracked())
				}
			}
		})
	}
}
