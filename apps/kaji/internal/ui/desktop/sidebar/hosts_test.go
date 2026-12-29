//go:build !js

package sidebar

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The workspaces of other hosts hold still under a resting pointer as those of the active one do, and the lists that load meanwhile show.
func TestOtherHostsHoldStillUnderThePointer(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "own", Title: "Own", ProjectID: "kaji"}})
		return core.View{Children: []core.Node{otherHostWorkspaces(cx, s, nil)}}
	}, nsgotest.Size(300, 900), nsgotest.Idiom(core.IdiomDesktop))
	put := func(rows ...string) {
		var list []state.HostWorkspace
		for i, row := range rows {
			host, id := row[:1], row[1:]
			list = append(list, state.HostWorkspace{HostID: host, HostName: "Host " + host, Workspace: protocol.Workspace{ID: id, Title: id, UpdatedAt: time.Now().Add(-time.Duration(i) * time.Minute)}})
		}
		app.Post(func() { s.RemoteWorkspaces.Set(list) })
		app.Settle()
	}
	shows := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, id := range []string{"m1", "m2", "m3", "a1"} {
			if app.Exists("id:host-ws-row-" + id[:1] + "-" + id[1:]) {
				got = append(got, id)
			}
		}
		slices.SortFunc(got, func(a, b string) int {
			y := func(id string) core.Points {
				return app.Find("id:host-ws-row-" + id[:1] + "-" + id[1:]).WindowFrame().Origin.Y
			}
			return int(y(a) - y(b))
		})
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	put("m1", "m2")
	shows("at first", "m1", "m2")
	app.Post(func() { s.Shell.FreezeSidebar(state.FreezePointer, true) })
	app.Settle()
	put("m2", "m3", "m1", "a1")
	shows("under the pointer", "m1", "m2", "a1")
	put("m2", "a1")
	shows("with one gone", "m2", "a1")
	app.Post(func() { s.Shell.FreezeSidebar(state.FreezePointer, false) })
	app.Settle()
	put("m2", "m3", "m1", "a1")
	shows("once the pointer is gone", "a1", "m2", "m3", "m1")
}

// The options menu is made with the sidebar, and speaks the language that the user has picked since.
func TestListOptionsFollowTheLanguage(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{Children: []core.Node{listOptions(cx, s, core.NewSignal(cx, false))}}
	}, nsgotest.Size(500, 900), nsgotest.Idiom(core.IdiomDesktop))
	for _, lang := range []string{"en", "ja"} {
		app.Post(func() { s.Scope.SetLocale(lang) })
		app.Settle()
	}
	app.Press("id:sidebar-options")
	app.Advance(time.Second)
	app.Screenshot("options")
	for id, want := range map[string]string{"sidebar-labels": locales.In("ja").LabelsTitle(), "sidebar-display": locales.In("ja").SidebarDisplay()} {
		if got := app.Find("id:" + id).Props.Label; got != want {
			t.Errorf("%s says %q, want %q", id, got, want)
		}
	}
}
