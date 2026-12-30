package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBrowserTabsComeBackAfterARestart leaves tabs of several kinds open and starts the app again on the same device.
func TestBrowserTabsComeBackAfterARestart(t *testing.T) {
	storage := map[string]string{}
	launch := func(t *testing.T, opts BootOptions) (*AppState, *nsgotest.App) {
		var s *AppState
		opts.SkipFirstRun, opts.LocalHomeDir = true, t.TempDir()
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s = NewAppState(cx, opts)
			return core.Group{}
		}, nsgotest.Size(900, 600), nsgotest.Storage(storage), nsgotest.Secrets(map[string]string{}))
		app.Settle()
		return s, app
	}
	var user, session, narrow, remote string
	t.Run("before", func(t *testing.T) {
		s, app := launch(t, BootOptions{})
		app.Post(func() {
			b := s.Browser
			s.Workspaces.Set([]protocol.Workspace{{ID: "ws"}, {ID: "old"}})
			user = b.OpenTab("ws", "http://localhost:3000/", true, false).ID
			b.NoteLoad(user, core.WebNavigation{URL: "http://localhost:3000/orders", Title: "Orders"})
			b.OpenTab("ws", "", false, false)
			session = b.OpenTab("ws", "https://name:secret@example.com/docs", true, true).ID
			narrow = b.OpenTab("other", "https://example.com/", true, false).ID
			b.SetViewport(narrow, 390, 844)
			remote = b.OpenTab("other", "http://localhost:8080/", false, false).ID
			b.updateTab(remote, func(t *BrowserTab) { t.HostID = "far" })
			b.OpenTabIn("gone", "ws", "https://example.org/", false, false)
			b.OpenTab("old", "https://example.net/", true, false)
			s.Workspaces.Set([]protocol.Workspace{{ID: "ws"}, {ID: "old", Archived: true}})
		})
		app.Settle()
		v, ok := app.Storage().GetItem("kaji.browserTabs")
		if !ok {
			t.Fatal("no tab was kept")
		}
		storage["kaji.browserTabs"] = v
	})
	t.Run("after", func(t *testing.T) {
		s, app := launch(t, BootOptions{})
		b := s.Browser
		var ids []string
		for _, tab := range b.Tabs.GetUntracked() {
			ids = append(ids, tab.ID)
		}
		if want := []string{user, session, narrow, remote}; !slices.Equal(ids, want) {
			t.Fatalf("the tabs are %v, want %v", ids, want)
		}
		if tab, _ := b.Tab(user); tab.URL != "http://localhost:3000/orders" || tab.SourceURL != tab.URL || tab.Label(s.Scope) != "Orders" || tab.Loading {
			t.Errorf("the user's tab is %+v", tab)
		}
		if tab, _ := b.Tab(session); tab.URL != "https://example.com/docs" || !tab.BySession {
			t.Errorf("the session's tab is %+v", tab)
		}
		if tab, _ := b.Tab(narrow); tab.ViewportW != 390 || tab.ViewportH != 844 {
			t.Errorf("the narrow tab is %+v", tab)
		}
		if tab, _ := b.Tab(remote); !tab.Away || tab.SourceURL != "" || tab.HostID != "far" {
			t.Errorf("the tab of another computer is %+v", tab)
		}
		if shown := b.Active.GetUntracked(); shown["ws"] != session || shown["other"] != narrow {
			t.Errorf("the workspaces show %v", shown)
		}
		awake := func(id string) bool { return core.Untracked(s.Scope, func() bool { return b.Awake(id) }) }
		if core.Untracked(s.Scope, b.PagesRun) {
			t.Error("a page runs that nobody looks at")
		}
		app.Post(func() {
			s.SelectedWorkspaceID.Set("ws")
			s.ActivePane.Set(PaneBrowser)
		})
		app.Settle()
		if !awake(session) || awake(user) {
			t.Errorf("on screen the shown tab runs: %v, and the one beside it: %v", awake(session), awake(user))
		}
		if next := b.OpenTab("ws", "https://example.com/new", false, false); next.Seq != 5 {
			t.Errorf("the next tab has the number %d", next.Seq)
		}
	})
	t.Run("further window", func(t *testing.T) {
		s, app := launch(t, BootOptions{FurtherWindow: true})
		if n := len(s.Browser.Tabs.GetUntracked()); n != 0 {
			t.Fatalf("a further window opens with %d tabs of the first one", n)
		}
		app.Post(func() { s.Browser.OpenTab("ws", "https://example.com/second", true, false) })
		app.Settle()
		if v, _ := app.Storage().GetItem("kaji.browserTabs"); v != storage["kaji.browserTabs"] {
			t.Fatalf("a further window wrote %s", v)
		}
	})
}

func TestSavedTabsLeaveOutArchivedWorkspacesAndPasswords(t *testing.T) {
	// tabsToSave archived workspace filtering & userinfo stripping.
	tabs := []BrowserTab{
		{ID: "t1", WorkspaceID: "w1", URL: "https://user:pass@example.com/path"},
		{ID: "t2", WorkspaceID: "w-arch", URL: "https://archived.example.com/"},
		{ID: "t3", WorkspaceID: "w1", URL: "file:///repo/index.html"},
	}
	saved := tabsToSave(tabs, map[string]string{"w1": "t1"}, map[string]string{"t3": "/repo"}, []protocol.Workspace{
		{ID: "w1"},
		{ID: "w-arch", Archived: true},
	})
	if len(saved) != 2 || saved[0].URL != "https://example.com/path" || !saved[0].Shown || saved[1].Folder != "/repo" {
		t.Fatalf("tabsToSave = %+v", saved)
	}
}
