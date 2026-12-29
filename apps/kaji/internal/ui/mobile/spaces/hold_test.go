//go:build !js

package spaces

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSpacesHoldStillUnderAFinger has the newest workspace take the first place while the user's hand is on the list: no row moves until the finger is up, and after a scroll not before the reader had the time to tap what they found.
func TestPhoneSpacesHoldStillUnderAFinger(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		navigation.Mount(s)
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabSpaces)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
	}, nsgotest.Size(390, 400), nsgotest.Idiom(core.IdiomPhone))
	now := time.Now()
	// put has the host report the workspaces with newest changed last.
	put := func(newest string) {
		var list []protocol.Workspace
		for i, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			at := now.Add(-time.Duration(i+1) * time.Minute)
			if id == newest {
				at = now
			}
			list = append(list, protocol.Workspace{ID: id, Title: "Talk " + id, ProjectID: "kaji", CreatedAt: at, UpdatedAt: at})
		}
		app.Post(func() { s.Workspaces.Set(list) })
		app.Settle()
	}
	order := func() []string {
		at := map[string]core.Points{}
		var walk func(v *nsgotest.View)
		walk = func(v *nsgotest.View) {
			if id, ok := strings.CutPrefix(v.Props.TestID, "ws-row-"); ok && len(id) == 1 {
				at[id] = v.WindowFrame().Origin.Y
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(app.Find("id:sidebar-list"))
		return slices.SortedFunc(maps.Keys(at), func(a, b string) int { return cmp.Compare(at[a], at[b]) })
	}
	first := func(what, want string) {
		t.Helper()
		if got := order(); len(got) != 8 || got[0] != want {
			t.Fatalf("%s: rows %v, want %s first", what, got, want)
		}
	}
	put("a")
	first("at first", "a")

	row := app.Find("id:ws-row-a").WindowFrame()
	finger := app.Touch("id:ws-row-a", core.Point{X: row.Size.Width / 2, Y: row.Size.Height / 2})
	put("c")
	first("with a finger on the list", "a")
	finger.Cancel()
	app.Advance(300 * time.Millisecond)
	first("once the finger is up", "c")

	app.DragScroll("id:spaces-scroll", core.Point{Y: 60}, 0)
	put("e")
	app.Advance(400 * time.Millisecond)
	first("just after a scroll", "c")
	app.Advance(time.Second)
	first("a moment after the scroll", "e")
}

// A swipe past half of a workspace's row archives it, and still asks first when that could lose work.
func TestPhoneSpacesFullSwipeArchives(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		navigation.Mount(s)
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabSpaces)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "a", Title: "Talk a", ProjectID: "kaji", UpdatedAt: time.Now(), CheckoutStatus: &protocol.CheckoutStatus{IsGitRepo: true, Dirty: true}}})
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
	}, nsgotest.Size(390, 700), nsgotest.Idiom(core.IdiomPhone))
	app.Settle()
	app.Pan("id:ws-row-a", core.Point{X: -40}, core.Point{X: -160})
	app.Advance(time.Second)
	if s.ArchiveConfirmWS.Get() != nil {
		t.Fatal("a short swipe archives")
	}
	app.Pan("id:ws-row-a", core.Point{X: -40}, core.Point{X: -300})
	app.WaitUntil(5*time.Second, func() bool { return s.ArchiveConfirmWS.Get() != nil })
	if id := s.ArchiveConfirmWS.Get().ID; id != "a" {
		t.Fatalf("asks about %q", id)
	}
}

// The workspaces of another computer hold still under a finger as those of this one do.
func TestPhoneSpacesOfOtherComputersHoldStill(t *testing.T) {
	app, s := startSpacesOf(t, false, spaceOf("own", "", false))
	now := time.Now()
	// put has the other computer list its workspaces with newest changed last.
	put := func(newest string, ids ...string) {
		var list []protocol.Workspace
		for i, id := range ids {
			at := now.Add(-time.Duration(i+1) * time.Minute)
			if id == newest {
				at = now
			}
			list = append(list, protocol.Workspace{ID: id, Title: "Far " + id, UpdatedAt: at})
		}
		app.Post(func() {
			s.RemoteSessions.Set(map[string]state.RemoteHost{"far": {ID: "far", Name: "Studio", ServerID: "s-far", Hub: true, Status: state.RemoteOnline, Workspaces: list}})
		})
		app.Settle()
	}
	y := func(id string) core.Points { return app.Find("id:host-ws-row-far-" + id).WindowFrame().Origin.Y }
	put("a", "a", "b", "c")
	if y("a") >= y("b") || y("b") >= y("c") {
		t.Fatalf("at first a, b and c are at %v, %v and %v", y("a"), y("b"), y("c"))
	}
	was := y("a")
	finger := app.Touch("id:host-ws-row-far-a", core.Point{X: 60, Y: 20})
	put("c", "a", "b", "c", "d")
	if y("a") != was || y("c") <= y("b") {
		t.Errorf("under the finger a went from %v to %v, with b at %v and c at %v", was, y("a"), y("b"), y("c"))
	}
	finger.Cancel()
	app.Advance(300 * time.Millisecond)
	if y("c") >= y("a") || !app.Exists("id:host-ws-row-far-d") {
		t.Errorf("once the finger is up c is at %v and a at %v", y("c"), y("a"))
	}
}

// The row's menu is made with the row, and speaks the language that the user has picked since.
func TestPhoneRowMenuFollowsTheLanguage(t *testing.T) {
	app, s := startSpacesOf(t, false, spaceOf("a", "", false))
	for _, lang := range []string{"en", "ja"} {
		app.Post(func() { s.Scope.SetLocale(lang) })
		app.Settle()
	}
	app.LongPress("id:ws-row-a")
	app.Advance(time.Second)
	if got, want := app.Find("id:ws-menu-more-a").Props.Label, locales.In("ja").NavMore(); got != want {
		t.Errorf("the rest of the menu is under %q, want %q", got, want)
	}
}
