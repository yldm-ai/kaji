//go:build !js && !android

package workspace

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheBrowserTakesTheKeysOfABrowser goes to the address by its key and types another one over it, and finds the title of a page on its tab.
func TestTheBrowserTakesTheKeysOfABrowser(t *testing.T) {
	const field = "id:browser-url-input"
	var s *state.AppState
	var id string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "orders"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneBrowser)
		id = s.Browser.OpenTab("w", "http://localhost:3000/", true, false).ID
		return core.Group{shortcuts.Bindings(s, func(action string) bool {
			a, ok := state.ShortcutActionByID(action)
			return ok && a.Run != nil && a.Run(s)
		}), BrowserPane(cx, s)}
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en", HasWebView: true}))
	app.Settle()
	app.Find("id:browser-tab-1 >> text:localhost:3000")
	app.Post(func() {
		s.Browser.NoteLoad(id, core.WebNavigation{URL: "http://localhost:3000/", Title: "Open orders"})
	})
	app.Settle()
	app.Find("id:browser-tab-1 >> text:Open orders")

	app.Key("mod+l")
	app.Settle()
	if v := app.Find(field); !v.Focused {
		t.Fatal("the address has not got the keyboard")
	}
	app.Key("mod+r")
	app.Settle()
	if did := app.FindMounted("id:browser-webview-" + id).WebCommands; !slices.ContainsFunc(did, func(c nsgotest.WebCommand) bool { return c.Command == nsgotest.WebReload }) {
		t.Fatalf("the page was asked for %v", did)
	}

	app.Post(func() { s.ActivePane.Set(state.PaneChat) })
	app.Settle()
	app.Post(func() {
		for _, action := range []string{"browser.address", "browser.reload"} {
			if a, _ := state.ShortcutActionByID(action); a.Live(s) {
				t.Errorf("%s is live without the browser", action)
			}
		}
	})
}

// TestFindInAPageOfTheBrowser looks for a text by the key of the find bar, goes on and back through the matches, and gives the keyboard to the page as it closes.
func TestFindInAPageOfTheBrowser(t *testing.T) {
	const bar, field, count = "id:browser-find-bar", "id:browser-find-input", "id:browser-find-count"
	var s *state.AppState
	var first, second string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.SplitPane.Set(state.PaneBrowser)
		second = s.Browser.OpenTab("w", "http://localhost:3000/two", true, false).ID
		first = s.Browser.OpenTab("w", "http://localhost:3000/", true, false).ID
		// The conversation beside the browser takes the same key wherever else the keyboard is.
		cx.OnKeyWith("mod+f", core.KeyOptions{When: core.KeyAlways}, func() { t.Error("the conversation took the key") })
		return core.Group{BrowserPane(cx, s), shortcuts.Bindings(s, func(action string) bool {
			a, ok := state.ShortcutActionByID(action)
			return ok && a.Run != nil && a.Run(s)
		})}
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en", HasWebView: true}))
	var asked []core.WebFind
	matches := 3
	app.FindWeb = func(v *nsgotest.View, f core.WebFind) (core.WebFindResult, error) {
		if v.Props.TestID != "browser-webview-"+first {
			t.Errorf("%s was searched", v.Props.TestID)
		}
		asked = append(asked, f)
		return core.WebFindResult{Found: strings.HasPrefix("invoice", f.Text), Matches: matches}, nil
	}
	expect := func(what string, want ...core.WebFind) {
		t.Helper()
		app.Settle()
		if !slices.Equal(asked, want) {
			t.Errorf("%s asked the page for %+v, want %+v", what, asked, want)
		}
		asked = nil
	}
	says := func(want string) {
		t.Helper()
		if got := app.FindMounted(count).Text; got != want {
			t.Errorf("the bar says %q, want %q", got, want)
		}
	}
	app.Settle()
	app.Focus("id:browser-url-input")
	app.Key("mod+f")
	expect("an empty field", core.WebFind{})
	if s.PaneFindOpen.GetUntracked() {
		t.Error("the find bar of the editor opened as well")
	}
	if !app.Find(field).Focused {
		t.Fatal("the field has not got the keyboard")
	}
	app.Type(field, "inv")
	app.Settle()
	says("3 matches")
	if last := asked[len(asked)-1]; last != (core.WebFind{Text: "inv"}) {
		t.Errorf("the page was asked for %+v", last)
	}
	asked = nil
	app.Key("enter")
	app.Key("shift+enter")
	expect("Enter and Shift+Enter", core.WebFind{Text: "inv"}, core.WebFind{Text: "inv", Backward: true})
	matches = 1000
	app.Press("id:browser-find-next")
	expect("the button", core.WebFind{Text: "inv"})
	says("1,000+ matches")
	// Windows and iOS do not count.
	matches = 0
	app.Press("id:browser-find-prev")
	expect("the button back", core.WebFind{Text: "inv", Backward: true})
	says("")
	matches = 5
	app.Navigate("id:browser-webview-"+first, core.WebNavigation{URL: "http://localhost:3000/three", Title: "Orders"})
	expect("the next page", core.WebFind{Text: "inv"})
	says("5 matches")
	app.Key("mod+a")
	app.Type(field, "receipt")
	app.Settle()
	asked = nil
	says("No matches")
	if !app.Find("id:browser-find-next").Props.Disabled {
		t.Error("there is a next match of a text the page has not got")
	}
	app.Focus(field)
	app.Key("escape")
	expect("Escape", core.WebFind{})
	if app.Exists(bar) {
		t.Error("Escape left the bar open")
	}
	if !app.Find("id:browser-webview-" + first).Focused {
		t.Error("the page has not got the keyboard")
	}

	// From the page the key opens the bar with the text of before, and another tab closes it.
	app.Key("mod+f")
	expect("the key again", core.WebFind{Text: "receipt"})
	app.Post(func() { s.Browser.Activate("w", second) })
	expect("another tab", core.WebFind{})
	if app.Exists(bar) {
		t.Error("the bar stayed over another tab")
	}

	// A page that cannot be loaded leaves the one before behind the message, where nobody sees its matches.
	app.Post(func() { s.Browser.Activate("w", first) })
	app.Settle()
	app.Focus("id:browser-url-input")
	app.Key("mod+f")
	expect("the key in the first tab", core.WebFind{Text: "receipt"})
	app.Post(func() { s.Browser.NoteFailure(first, errors.New("refused")) })
	expect("a page that failed", core.WebFind{})
	if app.Exists(bar) {
		t.Error("the bar stayed over the message")
	}
}

// TestTheConversationFindsWithoutAPage leaves the key of the find bar to the conversation while the browser has no page to look in, and where its pages cannot be asked.
func TestTheConversationFindsWithoutAPage(t *testing.T) {
	for name, c := range map[string]struct {
		os  core.OS
		url string
	}{"start page": {core.OSMacOS, ""}, "web": {core.OSWeb, "http://localhost:3000/"}} {
		t.Run(name, func(t *testing.T) {
			took := 0
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
				s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
				s.SelectedWorkspaceID.Set("w")
				s.ActiveNav.Set(state.NavWorkspace)
				s.ActivePane.Set(state.PaneChat)
				s.SplitPane.Set(state.PaneBrowser)
				s.Browser.OpenTab("w", c.url, true, false)
				cx.OnKeyWith("mod+f", core.KeyOptions{When: core.KeyAlways}, func() { took++ })
				return BrowserPane(cx, s)
			}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: c.os, Locale: "en", HasWebView: true}))
			app.Settle()
			app.Focus("id:browser-url-input")
			app.Key("mod+f")
			app.Settle()
			if took != 1 || app.Exists("id:browser-find-bar") {
				t.Errorf("the conversation took the key %d times, and the bar of the browser shows: %v", took, app.Exists("id:browser-find-bar"))
			}
		})
	}
}

// TestLocalPageFollowsItsScript starts a script again on another port, which its button names and opens.
func TestLocalPageFollowsItsScript(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneBrowser)
		return BrowserPane(cx, s)
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en", HasWebView: true}))
	for _, port := range []int{3000, 3001} {
		app.Post(func() {
			s.WorkspaceScripts.Set([]protocol.ScriptStatus{{ScriptID: "dev", Name: "dev", Running: true, Port: port}})
		})
		app.Settle()
		app.Find(fmt.Sprintf("text:dev :%d", port))
	}
	app.Press("text:dev :3001")
	app.Settle()
	if got := app.Find("id:browser-url-input").Text; !strings.Contains(got, ":3001") {
		t.Errorf("the button for port 3001 opened %q", got)
	}
}
