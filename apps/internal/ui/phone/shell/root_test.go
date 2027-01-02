//go:build !js

package shell

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// every has all the common tabs.
var every = Client{Tabs: []Tab{Team, Control, Spaces, Hosts}, Theme: palette.PhoneTheme}

func startRoot(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{Client: every, App: s}
	}, append([]nsgotest.Option{nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`})}, opts...)...)
	app.Settle()
	return app, s
}

func TestPhoneRoutesWithAndWithoutAHost(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(844, 390), nsgotest.Idiom(core.IdiomPhone))
	app.WaitFor("id:tabbar", 3*time.Second)
	host := s.ActiveHostID.GetUntracked()
	app.Post(func() { s.ActiveHostID.Set("") })
	app.WaitFor("id:campus-pair", 3*time.Second)
	app.WaitForGone("id:tabbar", 3*time.Second)
	app.Post(func() { s.ActiveHostID.Set(host) })
	app.WaitFor("id:tabbar", 3*time.Second)
	app.WaitForGone("id:campus-pair", 3*time.Second)
	if app.Exists("id:left-sidebar") {
		t.Fatal("desktop sidebar mounted in the phone layout")
	}
}

// A tablet is wide and still has the phone's pages, so Usage is its page and not the desktop's dialog over it.
func TestTabletOpensUsageOnce(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:usage-modal", 3*time.Second)
	app.Settle()
	if n := len(app.Query("id:usage-modal")); n != 1 {
		t.Fatalf("Usage is open %d times", n)
	}
}

// The tabs beside a page go away and come back by the page's own key and by the desktop's, and stay as they were left on the next launch. Without a page they always show.
func TestTabletPutsTheListAway(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	shown := func(want bool, what string) {
		t.Helper()
		app.Settle()
		if got := app.Exists("id:phone-tabs-column"); got != want {
			t.Fatalf("%s: the list shows %v", what, got)
		}
		if app.Exists("id:phone-tabs-resize") != want {
			t.Fatalf("%s: the handle and the list differ", what)
		}
	}
	app.Key("mod+b")
	shown(true, "the key without a page")
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:usage-modal", 3*time.Second)
	if label := app.Find("id:phone-list-toggle").Props.Label; label != "Hide the list" {
		t.Fatalf("the key says %q", label)
	}
	app.Press("id:phone-list-toggle")
	shown(false, "put away")
	if x := app.Find("id:usage-modal").WindowFrame().Origin.X; x != 0 {
		t.Fatalf("the page starts at %v beside a list that is away", x)
	}
	if label := app.Find("id:phone-list-toggle").Props.Label; label != "Show the list" {
		t.Fatalf("the key says %q", label)
	}
	app.Key("mod+b")
	shown(true, "the keyboard brought it back")
	app.Key("mod+b")
	shown(false, "the keyboard put it away")
	if !app.Exists("id:usage-modal") {
		t.Fatal("the key of the list closed the page")
	}
	// Whoever asks for a tab sees it.
	app.Post(func() { navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabHosts) })
	shown(true, "another tab")
	app.Press("id:phone-list-toggle")
	shown(false, "put away again")
	app.Resize(390, 844)
	app.Settle()
	if app.Exists("id:phone-list-toggle") || !app.Exists("id:btn-mobile-back") {
		t.Fatal("one column has no way back")
	}
	app.Resize(1024, 768)
	shown(false, "folded and unfolded")

	kept := `{"version":0,"value":true}`
	if got, ok := app.Storage().GetItem("kaji.phoneListHidden"); !ok || got != kept {
		t.Fatalf("kept %q", got)
	}
	app, s = startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.phoneListHidden": kept}))
	shown(true, "the next launch, without a page")
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:usage-modal", 3*time.Second)
	shown(false, "the next launch, with a page")
}

func TestTabletListIsDraggedWiderAndNarrower(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:usage-modal", 3*time.Second)
	// The page slides in.
	app.Advance(time.Second)
	width := func() core.Points {
		t.Helper()
		app.Settle()
		list, page := app.Find("id:phone-tabs-column").WindowFrame(), app.Find("id:usage-modal").WindowFrame()
		if page.Origin.X != list.Size.Width || page.Origin.X+page.Size.Width != 1024 {
			t.Fatalf("the list takes %v and the page %v", list, page)
		}
		return list.Size.Width
	}
	given := width()
	app.Drag("id:phone-tabs-resize", core.Point{X: -60})
	if got := width(); got > given-40 || got < given-60 {
		t.Fatalf("dragged 60 points narrower the list went from %v to %v", given, got)
	}
	app.Drag("id:phone-tabs-resize", core.Point{X: -300})
	if got := width(); got != tabsNarrowest {
		t.Fatalf("the narrowest list is %v", got)
	}
	app.Drag("id:phone-tabs-resize", core.Point{X: 400})
	if got := width(); got != tabsWidest {
		t.Fatalf("the widest list is %v", got)
	}
	if kept := navigation.Of(s.Shell).ListWidth.GetUntracked(); kept != float64(tabsWidest) {
		t.Fatalf("kept %v", kept)
	}
}

func TestTabsWidth(t *testing.T) {
	for _, c := range []struct{ window, wanted, want core.Points }{
		{670, 0, 320}, {1024, 0, 389.12}, {1366, 0, 390},
		{1024, 300, 300}, {1024, 100, 280}, {1366, 900, 480},
		// Held upright a tablet has less room, and the page keeps enough for a conversation.
		{744, 480, 404}, {670, 480, 330},
	} {
		if got := tabsWidth(c.window, c.wanted); got < c.want-.01 || got > c.want+.01 {
			t.Errorf("a window of %v with %v wanted gives the tabs %v, not %v", c.window, c.wanted, got, c.want)
		}
	}
}

// After an update that changed the default keys, a tablet with a keyboard compares them, and one without keeps the comparison for later.
func TestTabletWithAKeyboardLearnsTheNewKeys(t *testing.T) {
	for _, keyboard := range []bool{false, true} {
		var s *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1"})
			return Root{Client: every, App: s}
		}, nsgotest.Size(1024, 768), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, HardwareKeyboard: keyboard}), nsgotest.Storage(map[string]string{
			"kaji.language":            `{"version":0,"value":"en"}`,
			"kaji.onboardingCompleted": `{"version":0,"value":true}`,
			"kaji.lastSeenRelease":     `{"version":0,"value":"0.0.1"}`,
		}))
		app.Settle()
		app.Post(func() { s.ConnStatus.Set("connected") })
		app.WaitFor("id:changelog-dialog", 3*time.Second)
		if got := app.Exists("id:whats-new-keys"); got != keyboard {
			t.Errorf("with a keyboard %v the sheet compares the keys: %v", keyboard, got)
		}
	}
}

// Another computer's pages start at their top, however far down the last one's were read.
func TestAnotherComputerHasPagesOfItsOwn(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	talks := func() {
		var spaces []protocol.Workspace
		var sessions []protocol.SessionSnapshot
		for i := range 40 {
			id := fmt.Sprint("w", i)
			spaces = append(spaces, protocol.Workspace{ID: id, Title: "Talk " + id, ProjectID: "kaji"})
			sessions = append(sessions, protocol.SessionSnapshot{ID: "s-" + id, WorkspaceID: id, Title: id, Provider: "codex", UpdatedAt: time.Now().Add(-time.Duration(i) * time.Minute)})
		}
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		s.Workspaces.Set(spaces)
		s.Sessions.Set(sessions)
	}
	app.Post(func() {
		s.Hosts.Set([]state.HostEntry{{ID: "a", URL: "ws://127.0.0.1:1"}, {ID: "b", URL: "ws://127.0.0.1:1"}})
		s.ActiveHostID.Set("a")
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabControl)
		talks()
	})
	app.Settle()
	const list = "id:phone-tabs-column >> id:control-list"
	app.ScrollTo(list, core.Point{Y: 300})
	app.Settle()
	if y := app.Find(list).Offset.Y; y < 200 {
		t.Fatalf("the list scrolled only %v", y)
	}
	app.Post(func() {
		s.ActiveHostID.Set("b")
		talks()
	})
	app.Settle()
	if host := s.ActiveHostID.GetUntracked(); host != "b" {
		t.Fatalf("the phone is on %q", host)
	}
	if y := app.Find(list).Offset.Y; y > 1 {
		t.Errorf("the other computer's list opens %v down", y)
	}
}

// Beside the tabs stands a list of the sessions until a page is opened, and then the page alone. An iPad whose trackpad makes a web view call it a desktop has both columns too.
func TestTabletListsTheSessionsUntilAPageOpens(t *testing.T) {
	for name, idiom := range map[string]core.Idiom{"tablet": core.IdiomTablet, "a tablet's web view with a trackpad": core.IdiomDesktop} {
		t.Run(name, func(t *testing.T) {
			app, s := startRoot(t, nsgotest.Size(744, 1133), nsgotest.Idiom(idiom))
			app.Post(func() {
				s.ConnStatus.Set("connected")
				s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Talk"}})
				s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s", WorkspaceID: "w", Title: "Talk", Provider: "codex", UpdatedAt: time.Now()}})
			})
			app.WaitFor("id:sessions-landing >> id:sessions-row-s", 3*time.Second)
			list, page := app.Find("id:phone-tabs-column").WindowFrame(), app.Find("id:sessions-landing").WindowFrame()
			if page.Origin.X != list.Size.Width || page.Origin.X+page.Size.Width != 744 {
				t.Fatalf("the list takes %v and the sessions %v", list, page)
			}
			if app.Exists("id:btn-mobile-back") || app.Exists("id:phone-list-toggle") {
				t.Fatal("the sessions have a way back to nothing")
			}
			app.Post(func() { s.UsageOpen.Set(true) })
			app.WaitFor("id:usage-modal", 3*time.Second)
			app.WaitForGone("id:sessions-landing", 3*time.Second)
		})
	}
}

// A new conversation opens beside the tabs, leaves for a page that opens there, also the one that was open before, and keeps its text.
func TestTabletStartsAConversationBesideTheList(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	app.Post(func() {
		s.ConnStatus.Set("connected")
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Talk"}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s", WorkspaceID: "w", Title: "Talk", Provider: "codex"}})
		s.SelectWorkspace("w")
	})
	app.Settle()
	const text = "id:compose >> id:home-dispatch-input"
	open := func() {
		t.Helper()
		app.Press("id:compose-key")
		app.WaitFor(text, 3*time.Second)
		app.Settle()
	}
	open()
	list, page := app.Find("id:phone-tabs-column").WindowFrame(), app.Find("id:compose").WindowFrame()
	if page.Origin.X != list.Size.Width || page.Origin.X+page.Size.Width != 1024 {
		t.Fatalf("the list takes %v and the new conversation %v", list, page)
	}
	app.Type(text, "Fix the login")
	app.Post(func() { s.SelectWorkspace("w") })
	app.WaitForGone("id:compose", 3*time.Second)
	open()
	if got := app.Find(text).Text; got != "Fix the login" {
		t.Fatalf("the text is %q", got)
	}
	// In one column it has the window to itself, and the text comes along.
	app.Resize(390, 844)
	app.Settle()
	if w := app.Find("id:compose").WindowFrame().Size.Width; w != 390 {
		t.Fatalf("on a phone the new conversation is %v wide", w)
	}
	if got := app.Find(text).Text; got != "Fix the login" {
		t.Fatalf("folded, the text is %q", got)
	}
	app.Press("id:compose-close")
	app.WaitForGone("id:compose", 3*time.Second)
}

// A tablet has the phone's sheets, as a card in the middle of a wide window.
func TestTabletHasThePhonesSheets(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	app.Post(func() { s.AddHostOpen.Set(true) })
	app.WaitFor("id:add-host-dialog >> id:add-host-submit", 3*time.Second)
	app.Advance(time.Second)
	app.Settle()
	if at := app.Find("id:add-host-dialog").WindowFrame(); at.Size.Width != 560 || at.Origin.X != 232 || at.Origin.Y+at.Size.Height != 744 {
		t.Fatalf("the sheet stands at %v", at)
	}
	app.Resize(390, 844)
	app.Settle()
	if at := app.Find("id:add-host-dialog").WindowFrame(); at.Size.Width != 390 || at.Origin.Y+at.Size.Height != 844 {
		t.Fatalf("on a phone the sheet stands at %v", at)
	}
}
