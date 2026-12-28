//go:build !js && !android

package workspace

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func click(app *nsgotest.App, at string, button core.MouseButton) {
	app.MouseDown(at, button)
	app.MouseUp(at, button)
	app.Settle()
}

// menuItems are the IDs of the menu items on screen that begin with prefix, in order.
func menuItems(app *nsgotest.App, prefix string) []string {
	var ids []string
	for _, v := range app.Query("role:menuitem") {
		if strings.HasPrefix(v.Props.TestID, prefix) {
			ids = append(ids, v.Props.TestID)
		}
	}
	return ids
}

// A middle click closes a tab that has a close button, and no other button and no other tab does.
func TestMiddleClickClosesATab(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.UseWorkbench()
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Workspace", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s1", WorkspaceID: "w", Title: "Tab One"}, {ID: "s2", WorkspaceID: "w", Title: "Tab Two"}})
		s.SelectedWorkspaceID.Set("w")
		s.SelectedSessionID.Set("s1")
		s.ActivePane.Set(state.PaneChat)
		s.SplitPane.Set(state.PaneScripts)
		s.OpenToolPanes.Set([]state.PaneKind{state.PaneScripts, state.PaneBrowser})
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, chat.NewConversationState(cx))
		return core.View{Children: []core.Node{documentTabs(cx, s, c), besideTabs(cx, s)}}
	}, nsgotest.Size(900, 120), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	for _, tab := range []string{"id:session-tab-s2", "id:tab-browser"} {
		click(app, tab, core.MouseButtonBack)
		if !app.Exists(tab) {
			t.Fatalf("the back button closed %s", tab)
		}
		click(app, tab, core.MouseButtonMiddle)
		if app.Exists(tab) {
			t.Errorf("a middle click left %s open", tab)
		}
	}
	if !app.Exists("id:session-tab-s1") || !app.Exists("id:tab-scripts") {
		t.Error("another tab closed too")
	}
}

// The tabs of the browser close with the middle button and from their menu, and the last one stays, as it has no close button.
func TestBrowserTabsCloseByMouse(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneBrowser)
		for i := range 4 {
			s.Browser.OpenTab("w", fmt.Sprintf("http://localhost:3000/%d", i), true, false)
		}
		return BrowserPane(cx, s)
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en", HasWebView: true}))
	app.Settle()
	tabs := func() []state.BrowserTab {
		return core.Untracked(s.Scope, func() []state.BrowserTab { return s.Browser.WorkspaceTabs("w") })
	}
	tab := func(i int) string { return fmt.Sprintf("id:browser-tab-%d", tabs()[i].Seq) }
	open := tabs()

	click(app, tab(0), core.MouseButtonMiddle)
	if got := tabs(); len(got) != 3 || got[0].ID != open[1].ID {
		t.Fatalf("a middle click on the first tab left %+v", got)
	}
	app.RightClick(tab(1))
	app.Press(fmt.Sprintf("id:browser-tab-copy-url-%d", tabs()[1].Seq))
	if app.Clipboard != "http://localhost:3000/2" {
		t.Errorf("the address copied is %q", app.Clipboard)
	}
	app.RightClick(tab(1))
	app.Press(fmt.Sprintf("id:browser-tab-menu-%d-close-others", tabs()[1].Seq))
	app.Settle()
	if got := tabs(); len(got) != 1 || got[0].ID != open[2].ID {
		t.Fatalf("closing the others left %+v", got)
	}
	click(app, tab(0), core.MouseButtonMiddle)
	if got := tabs(); len(got) != 1 || got[0].ID != open[2].ID {
		t.Fatalf("a middle click on the last tab left %+v", got)
	}
}

// A right click on a file of the tree opens what its button opens. On a file the filter found it leaves out what would change the files.
func TestRightClickOnAFileOfTheTree(t *testing.T) {
	s, host := startLive(t, explorerPage)
	files := []protocol.FileEntry{{Name: "lib", Path: "lib", IsDir: true}, {Name: "a.go", Path: "a.go"}}
	host.answer(protocol.MsgFileListReq, files)
	host.answer(protocol.MsgFileSearchReq, files)
	s.state.WorkspaceFiles.Set(files)
	for _, name := range []string{"a.go", "lib"} {
		s.WaitFor("id:explorer-menu-"+name, 3*time.Second)
		s.Press("id:explorer-menu-" + name)
		s.Settle()
		want := menuItems(s.App, "")
		s.Key("escape")
		s.WaitForGone("id:explorer-copy-full-path-"+name, 3*time.Second)
		s.RightClick("id:explorer-file-" + name)
		s.Settle()
		if got := menuItems(s.App, ""); len(got) < 5 || !slices.Equal(got, want) {
			t.Errorf("a right click on %s offers %q, its button %q", name, got, want)
		}
		s.Key("escape")
		s.WaitForGone("id:explorer-copy-full-path-"+name, 3*time.Second)
	}

	s.RightClick("id:explorer-file-a.go")
	s.Press("id:explorer-rename-a.go")
	s.WaitFor("id:explorer-rename-bar", 3*time.Second)

	s.Type("id:explorer-filter-input", "a.go")
	s.Advance(time.Second)
	s.WaitFor("id:explorer-result-a.go", 5*time.Second)
	s.RightClick("id:explorer-result-a.go")
	s.Settle()
	if got := menuItems(s.App, "explorer-"); !slices.Contains(got, "explorer-copy-full-path-a.go") || slices.Contains(got, "explorer-rename-a.go") {
		t.Errorf("the menu of a found file has %q", got)
	}
}

// The header of a changed file and its row in the tree of the changes have the menu of a file named in a reply. Of a deleted file only the name can be copied.
func TestRightClickOnAChangedFile(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		return diffPane(cx, st)
	}, nsgotest.Size(1200, 500), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() {
		st.DiffFiles.Set([]protocol.CheckoutDiffFile{
			{Path: "pkg/kept.go", Status: "modified", Additions: 1, OldContent: "package a\n", NewContent: "package a\n// changed\n"},
			{Path: "pkg/gone.go", Status: "deleted", Deletions: 1, OldContent: "package a\n"},
		})
	})
	app.Settle()
	for file, opens := range map[string]bool{"kept.go": true, "gone.go": false} {
		for _, at := range []string{"id:diff-file-toggle-pkg/" + file, "id:diff-file-tree >> text:" + file} {
			app.RightClick(at)
			app.Settle()
			got := menuItems(app, "reference-")
			if slices.Contains(got, "reference-open") != opens || !slices.Contains(got, "reference-copy-path") {
				t.Errorf("a right click on %s of %s offers %q", at, file, got)
			}
			app.Press("id:reference-copy-path")
			app.Settle()
			if want := "/repo/pkg/" + file; app.Clipboard != want {
				t.Errorf("the path copied is %q, want %q", app.Clipboard, want)
			}
		}
	}
}
