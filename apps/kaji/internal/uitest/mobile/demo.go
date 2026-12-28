package mobile

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// MobileDemo looks at every page of the phone with the demo computer, which has to answer by itself whatever a page asks for.
func MobileDemo(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en"}), fixture.EnglishStorage(nil))
	app.WaitFor("id:campus-demo", 5*time.Second)
	app.Post(func() {
		// It hides the messages after it, which are counted.
		st.Toasts.Limit = 1
		st.Toasts.Show(ui.ToastContent{Title: "before", Duration: -1})
	})
	app.Press("id:campus-demo")
	app.WaitUntil(20*time.Second, func() bool { return len(st.Sessions.GetUntracked()) == 4 })
	seen := 0
	quiet := func(page string) {
		t.Helper()
		app.Settle()
		app.Advance(500 * time.Millisecond)
		app.Settle()
		if n := st.Toasts.Waiting(); n > seen {
			t.Errorf("%s: the demo says that it cannot do something nobody asked for", page)
			seen = n
		}
		if app.Exists("text:This is the demo. That needs a computer with Kaji.") {
			t.Errorf("%s shows what the demo cannot do", page)
		}
	}
	for _, tab := range []string{"tab-control", "tab-spaces", "tab-hosts", "tab-team"} {
		fixture.PressMobileTab(app, tab)
		quiet(tab)
		app.Screenshot("demo/" + tab)
		if !app.Exists("id:demo-leave") {
			t.Errorf("%s does not say that it is a demo", tab)
		}
	}
	show := func(name string, open func(*navigation.Stack)) {
		app.Post(func() { open(navigation.Of(st.Shell)) })
		quiet(name)
		app.Screenshot("demo/" + name)
		app.Post(func() { navigation.Of(st.Shell).LeaveOverlays() })
		app.Settle()
	}
	show("orders", func(n *navigation.Stack) { n.OpenStudioOrders() })
	for _, id := range []string{"groups", "operations", "hire"} {
		show("team-"+id, func(n *navigation.Stack) { n.OpenPhoneDetail(navigation.PhoneTeamDetail, id) })
	}
	for _, page := range []navigation.PhonePage{navigation.PhoneUsage, navigation.PhoneNotifications, navigation.PhoneSessions} {
		show(string(page), func(n *navigation.Stack) { n.OpenPhoneDetail(page, "") })
	}
	show("host", func(n *navigation.Stack) {
		n.OpenPhoneDetail(navigation.PhoneHost, st.ActiveHostID.GetUntracked())
		app.Settle()
		// It is a part of the app: no address and no version of its own.
		for _, made := range []string{"text:/demo:/", "text:/^vdemo/"} {
			if app.Exists(made) {
				t.Errorf("the page of the demo computer shows %s", made)
			}
		}
	})
	for _, nav := range []state.NavSection{state.NavAutomations, state.NavProjects} {
		show("section-"+string(nav), func(n *navigation.Stack) { n.OpenMoreDestination(nav) })
	}
	for _, sec := range state.SettingsSections {
		show("settings-"+sec.ID, func(*navigation.Stack) { preferences.OpenSettingsPage(st, sec.ID) })
	}
	for _, s := range st.Sessions.GetUntracked() {
		show("thread-"+s.ID, func(*navigation.Stack) { st.OpenSession(s.ID) })
	}

	// Its login fix has changes to look at, and the pages beside the conversation answer as well.
	login := st.Sessions.GetUntracked()[0].ID
	for _, s := range st.Sessions.GetUntracked() {
		login = min(login, s.ID)
	}
	for _, pane := range []state.PaneKind{state.PaneDiff, state.PaneEditor, state.PaneGit} {
		app.Post(func() { st.OpenSession(login) })
		app.Settle()
		app.Post(func() { st.OpenPane(pane) })
		if pane == state.PaneDiff {
			app.WaitFor("id:diff-viewer >> text:/func \\(m \\*Sessions\\) Use/", 5*time.Second)
		}
		if pane == state.PaneEditor {
			app.WaitFor("id:explorer-entry-session.go", 5*time.Second)
		}
		quiet("pane-" + string(pane))
		app.Screenshot("demo/pane-" + string(pane))
		if pane == state.PaneEditor {
			app.Press("id:explorer-entry-session.go")
			app.WaitUntil(5*time.Second, func() bool { return strings.Contains(st.OpenFileContent.GetUntracked(), "const idle = time.Hour") })
			quiet("an open file")
			app.Screenshot("demo/file")
		}
		app.Post(func() { navigation.Of(st.Shell).LeaveOverlays() })
		app.Settle()
	}
}
