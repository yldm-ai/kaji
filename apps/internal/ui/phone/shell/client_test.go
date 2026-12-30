//go:build !js

package shell

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
)

// A client with a tab and a page of its own and only one of the common tabs, on which the shell has to make do without the others.
func TestAClientChoosesItsTabsAndPages(t *testing.T) {
	const today, note navigation.PhonePage = "today", "note"
	shows := func(id string) func(*core.Scope, *state.AppState, string) core.Node {
		return func(_ *core.Scope, _ *state.AppState, about string) core.Node {
			return core.View{TestID: id + about, Style: phone.Fill}
		}
	}
	small := Client{
		Tabs: []Tab{
			{ID: "today", Icon: lucide.Sun, Text: func(*core.Scope) string { return "Today" }, Content: func(cx *core.Scope, app *state.AppState, _ *orderui.PhoneStudio) core.Node {
				return shows("today-page")(cx, app, "")
			}},
			Spaces,
		},
		Theme: palette.PhoneTheme,
		Pages: map[navigation.PhonePage]func(*core.Scope, *state.AppState, string) core.Node{note: shows("note-"), navigation.PhoneUsage: shows("own-usage")},
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{Client: small, App: s}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:today-page", 3*time.Second)
	for id, want := range map[string]bool{"tab-today": true, "tab-spaces": true, "tab-team": false, "tab-control": false, "tab-hosts": false} {
		if app.Exists("id:"+id) != want {
			t.Errorf("%s is in the bar: %v, want %v", id, !want, want)
		}
	}
	stack := navigation.Of(s.Shell)
	on := func(want navigation.MobileTab, when string) {
		t.Helper()
		app.Settle()
		if got := core.Untracked(s.Scope, stack.MobileTab); got != want {
			t.Errorf("%s: the tab is %q, want %q", when, got, want)
		}
	}
	on("today", "at the start")
	app.Press("id:tab-spaces")
	on(navigation.MobileTabSpaces, "after a press on Spaces")
	app.Post(func() { stack.MobileBack() })
	on("today", "after back")

	// What leads to a tab that this client does not have opens its first one.
	app.Press("id:tab-spaces")
	app.Post(func() { stack.SelectMobileTab(navigation.MobileTabHosts) })
	on("today", "after a link to Hosts")
	app.Press("id:tab-spaces")
	app.Post(func() {
		core.Untracked(s.Scope, func() bool { stack.LeaveOverlays(); s.ActiveNav.Set(state.NavBotHub); return true })
	})
	on("today", "after the bots were opened")

	app.Post(func() { stack.OpenPhoneDetail(note, "7") })
	app.WaitFor("id:note-7", 3*time.Second)
	app.Post(func() { stack.MobileBack() })
	app.WaitForGone("id:note-7", 3*time.Second)
	on("today", "after the client's page was left")
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:own-usage", 3*time.Second)
	if app.Exists("id:usage-modal") {
		t.Error("the common page of the usage shows as well as the client's")
	}
}
