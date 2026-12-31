//go:build !js && !android

package thread

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFindInAPageFromTheMenu opens the phone's find bar from the browser's menu and looks for a text in a page whose engine does not count.
func TestFindInAPageFromTheMenu(t *testing.T) {
	app := startFindablePage(t, core.OSIOS)
	var last core.WebFind
	app.FindWeb = func(_ *nsgotest.View, f core.WebFind) (core.WebFindResult, error) {
		last = f
		return core.WebFindResult{Found: f.Text == "order"}, nil
	}
	app.Press("id:browser-find")
	app.Settle()
	for text, says := range map[string]string{"order": "", "refund": "No matches"} {
		app.Clear("id:browser-find-input")
		app.Type("id:browser-find-input", text)
		app.Settle()
		if got := app.FindMounted("id:browser-find-count").Text; got != says {
			t.Errorf("%q: the bar says %q, want %q", text, got, says)
		}
	}
	app.Press("id:browser-find-close")
	app.Settle()
	if app.Exists("id:browser-find-input") || last != (core.WebFind{}) {
		t.Errorf("the search did not end: the page was asked for %+v", last)
	}
}

// TestNoFindInAPageOnAndroid leaves the row out where the web view cannot be asked for a text.
func TestNoFindInAPageOnAndroid(t *testing.T) {
	app := startFindablePage(t, core.OSAndroid)
	if !app.Exists("id:browser-copy-url") || app.Exists("id:browser-find") {
		t.Error("the menu offers to look for a text in the page")
	}
}

// startFindablePage shows the browser of a phone with a page, and its menu open.
func startFindablePage(t *testing.T, os core.OS) *nsgotest.App {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		providePhoneFind(cx)
		s := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneBrowser)
		s.Browser.OpenTab("w", "http://localhost:3000/", true, false)
		return phoneBrowserPage(cx, s)
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: os, Idiom: core.IdiomPhone, Locale: "en", HasWebView: true}))
	app.Settle()
	app.Press("id:browser-more")
	app.Settle()
	return app
}

// providePhoneFind has the browser show the phone's find bar, as the shell of the phone does.
func providePhoneFind(cx *core.Scope) {
	workspace.FindBar.Provide(cx, func(f workspace.FindControls) core.Node {
		return phone.Find{ID: f.ID, Value: f.Value, OnChange: f.OnChange, Placeholder: f.Placeholder, At: f.At, None: f.None, Prev: f.Prev, Next: f.Next, Close: f.Close}
	})
}
