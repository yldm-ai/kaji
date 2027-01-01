//go:build !js

package shell

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
)

// From iOS 26 the tabs and the headers are the system's bars, and everything in them still works.
func TestSystemBarsOfThePhone(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 26}, HeaderHeight: 44, SafeArea: core.Edges{Top: 47, Bottom: 34}}))
	app.WaitFor("id:tab-bar-system", 3*time.Second)
	sh := navigation.Of(s.Shell)
	for i, tab := range []navigation.MobileTab{navigation.MobileTabTeam, navigation.MobileTabControl, navigation.MobileTabSpaces, navigation.MobileTabHosts} {
		app.SelectTab("id:tab-bar-system", i)
		app.Settle()
		var got navigation.MobileTab
		app.Post(func() { got = sh.MobileTab() })
		app.Settle()
		if got != tab {
			t.Fatalf("tab %d opened %v, want %v", i, got, tab)
		}
		if n := len(app.Query("id:open-settings")); n != 1 {
			t.Errorf("tab %d has the way to Settings %d times", i, n)
		}
	}
	app.Press("id:open-settings")
	app.WaitFor("id:more-list", 3*time.Second)
	app.Back()
	app.WaitForGone("id:more-list", 3*time.Second)
	app.Find("id:tab-bar-system")
}

// The system's bar lays out nothing by itself, so that what the archive has at its end stood one above the other.
func TestTheKeysOfTheArchiveStandInOneLine(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 26}, HeaderHeight: 44, SafeArea: core.Edges{Top: 47, Bottom: 34}}))
	app.WaitFor("id:tab-bar-system", 3*time.Second)
	app.SelectTab("id:tab-bar-system", 2)
	app.Post(func() { s.ShowArchived.Set(true) })
	app.WaitFor("id:btn-mobile-back", 3*time.Second)
	app.Settle()
	search, options := app.Find("id:sidebar-search").WindowFrame(), app.Find("id:sidebar-options").WindowFrame()
	if search.Origin.Y != options.Origin.Y || options.Origin.X < search.Origin.X+search.Size.Width {
		t.Errorf("the search is at %v and the options at %v, want them side by side", search, options)
	}
}

// TestANoticeStandsInTheMiddle has as much room on both sides of a notice on a phone that is wider than one.
func TestANoticeStandsInTheMiddle(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(402, 874), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 26}, HeaderHeight: 44, SafeArea: core.Edges{Top: 47, Bottom: 34}}))
	app.Post(func() { s.NotifyInfo("Copied") })
	v := app.WaitFor("text:Copied", 3*time.Second)
	for v.Style.Glass == core.GlassNone {
		v = v.Parent
	}
	app.Settle()
	if f := v.WindowFrame(); f.Origin.X != 402-f.Origin.X-f.Size.Width {
		t.Errorf("the notice has %v at its left and %v at its right", f.Origin.X, 402-f.Origin.X-f.Size.Width)
	}
}

// The controls over a remote screen and the app's toasts, which the desktop has too, are the phone's glass.
func TestSharedOverlaysOfThePhoneAreGlass(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 26}, HeaderHeight: 44, SafeArea: core.Edges{Top: 47, Bottom: 34}}))
	glass := func(selector string) bool {
		found := false
		var within func(v *nsgotest.View)
		within = func(v *nsgotest.View) {
			found = found || v.Style.Glass != core.GlassNone
			for _, c := range v.Children {
				within(c)
			}
		}
		v := app.WaitFor(selector, 3*time.Second)
		within(v)
		for p := v.Parent; p != nil; p = p.Parent {
			found = found || p.Style.Glass != core.GlassNone
		}
		return found
	}
	app.Post(func() { s.NotifyInfo("Copied") })
	if !glass("text:Copied") {
		t.Error("a toast is not glass")
	}
	// Glass alone does not keep what is behind a toast out of its text.
	opaque := false
	for v := app.Find("text:Copied"); v != nil; v = v.Parent {
		if v.Style.Glass != core.GlassNone {
			opaque = v.Style.Background&0xff == 0xff
			break
		}
	}
	if !opaque {
		t.Error("the page shows through a toast")
	}
	app.Post(func() { s.Topics.Edit.Set(&state.TopicEdit{Topic: "Taxes"}) })
	app.WaitFor("id:topic-name-dialog", 3*time.Second)
	app.Post(func() { s.NotifyInfo("Renamed") })
	if !glass("text:Renamed") {
		t.Error("a toast over a sheet is not glass")
	}
	app.Post(func() { s.Topics.Edit.Set(nil) })
	app.WaitForGone("id:topic-name-dialog", 3*time.Second)
	app.Post(func() {
		s.Call.Shrunk.Set(true)
		s.Call.SessionID.Set("home")
	})
	if !glass("id:call-return") {
		t.Error("the bar of a call is not glass")
	}
	app.Post(func() { s.Call.SessionID.Set("") })
	app.WaitForGone("id:call-bar", 3*time.Second)
	// The options are there once the host offers one.
	app.Post(func() {
		s.RemoteDesktop.CanClip.Set(true)
		s.RemoteDesktop.Open.Set(true)
	})
	for _, id := range []string{"id:remote-desktop-options", "id:remote-desktop-scroll"} {
		if !glass(id) {
			t.Errorf("%s is not glass", id)
		}
	}
}

// On iOS 18 the header is part of the page, so its position includes the page's safe area.
func TestCallBarConsumesTopInsetOnce(t *testing.T) {
	const top = 44
	app, s := startRoot(t, nsgotest.Size(414, 896), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 18}, SafeArea: core.Edges{Top: top, Bottom: 34}}))
	headerTop := func() core.Points { return app.WaitFor("id:open-settings", 3*time.Second).WindowFrame().Origin.Y }
	before := headerTop()
	app.Post(func() { s.Call.Shrunk.Set(true); s.Call.SessionID.Set("home") })
	app.WaitFor("id:call-bar", 3*time.Second)
	app.Settle()
	bar := app.Find("id:call-bar").WindowFrame()
	if got, want := headerTop(), before+bar.Size.Height-top; got != want {
		t.Errorf("header at %v, want %v with the top safe area counted once", got, want)
	}
	app.Post(func() { s.Call.SessionID.Set("") })
	app.WaitForGone("id:call-bar", 3*time.Second)
	app.Settle()
	if got := headerTop(); got != before {
		t.Errorf("header stayed at %v after hanging up, want %v", got, before)
	}
}
