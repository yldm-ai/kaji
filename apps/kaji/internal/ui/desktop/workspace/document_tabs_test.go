//go:build !js && !android

package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Hovering a workbench tab keeps the hover background on the rounded tab pill instead of painting an unrounded inner box.
func TestWorkbenchTabHoverMatchesRoundedPill(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.UseWorkbench()
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Workspace", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "s1", WorkspaceID: "w", Title: "Tab One"},
			{ID: "s2", WorkspaceID: "w", Title: "Tab Two"},
		})
		s.SelectedWorkspaceID.Set("w")
		s.SelectedSessionID.Set("s1")
		s.ActivePane.Set(state.PaneChat)
		s.SplitPane.Set(state.PaneScripts)
		s.OpenToolPanes.Set([]state.PaneKind{state.PaneScripts, state.PaneBrowser})
		conv := chat.NewConversationState(cx)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		return core.View{
			Style: core.Style{Direction: core.Column},
			Children: []core.Node{
				documentTabs(cx, s, c),
				besideTabs(cx, s),
			},
		}
	}, nsgotest.Size(900, 120))
	app.Settle()

	findTabFrame := func(id string) (*nsgotest.View, *nsgotest.View) {
		t.Helper()
		btn := app.Find("id:" + id)
		for p := btn.Parent; p != nil; p = p.Parent {
			if p.Style.CornerRadius == 8 && p.Frame.Size.Height == 30 {
				return btn, p
			}
		}
		t.Fatalf("no rounded 30pt tab frame above %s", id)
		return nil, nil
	}

	// Hovering the selected session tab must not paint a separate background on the inner button.
	app.Hover("id:session-tab-s1")
	app.Settle()
	btn1, frame1 := findTabFrame("session-tab-s1")
	if btn1.Style.Background != 0 {
		t.Errorf("selected session tab inner button painted hover background %v", btn1.Style.Background)
	}
	if frame1.Style.Background == 0 {
		t.Error("selected session tab frame lost its selected background")
	}

	// Hovering an unselected session tab highlights the rounded frame, not an unrounded inner box.
	app.Hover("id:session-tab-s2")
	app.Settle()
	btn2, frame2 := findTabFrame("session-tab-s2")
	if btn2.Style.Background != 0 {
		t.Errorf("unselected session tab inner button painted hover background %v", btn2.Style.Background)
	}
	if frame2.Style.Background == 0 {
		t.Error("unselected session tab frame did not receive hover background")
	}

	// Hovering a selected tool tab must not paint a separate background on the inner button.
	app.Hover("id:tab-scripts")
	app.Settle()
	btnScripts, frameScripts := findTabFrame("tab-scripts")
	if btnScripts.Style.Background != 0 {
		t.Errorf("selected tool tab inner button painted hover background %v", btnScripts.Style.Background)
	}
	if frameScripts.Style.Background == 0 {
		t.Error("selected tool tab frame lost its selected background")
	}

	// Hovering an unselected tool tab highlights its rounded frame.
	app.Hover("id:tab-browser")
	app.Settle()
	btnBrowser, frameBrowser := findTabFrame("tab-browser")
	if btnBrowser.Style.Background != 0 {
		t.Errorf("unselected tool tab inner button painted hover background %v", btnBrowser.Style.Background)
	}
	if frameBrowser.Style.Background == 0 {
		t.Error("unselected tool tab frame did not receive hover background")
	}
}

func TestWorkbenchSessionTabGeometry(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Workbench"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "a", WorkspaceID: "w", Title: "Review dependencies"},
			{ID: "b", WorkspaceID: "w", Title: "Export"},
			{ID: "c", WorkspaceID: "w", Title: "Release notes"},
		})
		s.SelectedWorkspaceID.Set("w")
		s.SelectedSessionID.Set("a")
		s.ActivePane.Set(state.PaneChat)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, chat.NewConversationState(cx))
		return documentTabs(cx, s, c)
	}, nsgotest.Size(900, 90), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	frames := func() [3]core.Bounds {
		return [3]core.Bounds{app.Find("id:session-tab-a").WindowFrame(), app.Find("id:session-tab-b").WindowFrame(), app.Find("id:session-tab-c").WindowFrame()}
	}
	before := frames()
	app.Screenshot("tabs/first")
	if !app.Exists("id:workbench-new-chat") {
		t.Error("wide strip lost its direct draft action")
	}
	for _, id := range []string{"b", "c", "a"} {
		app.Press("id:session-tab-" + id)
		app.Post(func() {
			if got := s.SelectedSessionID.GetUntracked(); got != id {
				t.Errorf("selected %s, want %s", got, id)
			}
		})
		app.Settle()
		if id == "b" {
			app.Screenshot("tabs/second")
		}
		if got := frames(); got != before {
			t.Errorf("select %s moved visible tabs from %+v to %+v", id, before, got)
		}
	}
	app.Press("id:workbench-new-chat")
	app.Settle()
	app.Post(func() {
		if s.SelectedSessionID.GetUntracked() != "" {
			t.Error("plus did not show the workspace draft")
		}
	})
	app.Resize(250, 240)
	app.Settle()
	if app.Exists("id:workbench-new-chat") || !app.Exists("id:ws-new-tab") {
		t.Error("compact tab strip should keep the combined menu")
	}
}

func TestWorkbenchCloseSessionTabs(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Workbench"}, {ID: "x", Title: "Second"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "a", WorkspaceID: "w", Title: "Review dependencies"},
			{ID: "b", WorkspaceID: "w", Title: "Export"},
			{ID: "c", WorkspaceID: "w", Title: "Release notes"},
		})
		s.SelectedWorkspaceID.Set("w")
		s.SelectedSessionID.Set("b")
		s.ActivePane.Set(state.PaneChat)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, chat.NewConversationState(cx))
		return documentTabs(cx, s, c)
	}, nsgotest.Size(900, 320), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	check := func(selected, visible string) {
		t.Helper()
		app.Settle()
		app.Post(func() {
			if got := s.SelectedSessionID.GetUntracked(); got != selected {
				t.Errorf("selection = %q, want %q", got, selected)
			}
			sessions := s.Sessions.GetUntracked()
			if len(sessions) != 3 || sessions[0].Archived || sessions[1].Archived || sessions[2].Archived {
				t.Error("closing tabs changed session history")
			}
		})
		for _, id := range []string{"a", "b", "c"} {
			if app.Exists("id:session-tab-"+id) != strings.Contains(visible, id) {
				t.Fatalf("tab %s visibility disagrees with %q", id, visible)
			}
		}
	}
	check("b", "abc")
	app.Resize(900, 480)
	app.Settle()
	app.Press("id:session-tab-a")
	check("a", "abc")
	app.Press("id:ws-new-tab")
	app.WaitFor("id:ws-more-pane-browser", 3*time.Second)
	app.Settle()
	app.Screenshot("tabs/switch")
	for _, id := range []string{"tab-list-a", "tab-list-b", "tab-list-c", "btn-new-session", "ws-more-pane-diff", "ws-more-pane-terminal"} {
		if app.Exists("id:" + id) {
			t.Errorf("the tools menu repeats %s", id)
		}
	}
	app.Key("escape")
	app.WaitForGone("id:ws-more-pane-browser", 3*time.Second)
	app.Resize(900, 320)
	app.Settle()
	app.Press("id:session-tab-b")
	check("b", "abc")
	app.Press("id:session-tab-close-a")
	check("b", "bc")
	app.Press("id:session-tab-close-b")
	check("c", "c")
	app.Press("id:session-tabs-restore")
	app.WaitFor("id:session-tab-restore-a", 3*time.Second)
	app.Settle()
	app.Screenshot("tabs/restore")
	if f := app.Find("id:session-tab-restore-a").WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 900 {
		t.Errorf("restore menu clipped: %+v", f)
	}
	app.Press("id:session-tab-restore-a")
	check("a", "ac")
	app.Press("id:session-tab-c")
	app.Press("id:session-tab-close-c")
	check("a", "a")
	app.Press("id:session-tab-close-a")
	check("", "")
	app.Post(func() { s.SelectWorkspace("x") })
	app.Settle()
	if app.Exists("id:session-tabs-restore") {
		t.Fatal("another workspace inherited closed tabs")
	}
	app.Post(func() { s.SelectWorkspace("w") })
	check("", "")
	app.Post(func() { s.SelectSession("b") })
	check("b", "b")
	app.Post(func() { s.SelectSession("a") })
	check("a", "ab")
	app.RightClick("id:session-tab-a")
	app.Settle()
	app.Press("id:session-tab-a-close-right")
	check("a", "a")
	app.Resize(320, 320)
	app.Settle()
	closeButton := app.Find("id:session-tab-close-a").WindowFrame()
	add := app.Find("id:ws-new-tab").WindowFrame()
	if closeButton.Origin.X < 0 || closeButton.Origin.X+closeButton.Size.Width > add.Origin.X {
		t.Errorf("narrow tab close button %+v reaches the new tab button %+v", closeButton, add)
	}
	app.Press("id:session-tabs-restore")
	app.WaitFor("id:session-tab-restore-b", 3*time.Second)
	app.Settle()
	if f := app.Find("id:session-tab-restore-b").WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320 {
		t.Errorf("narrow restore menu clipped: %+v", f)
	}
}

func TestClosingKeyTakesTheSplitThenTheShownTab(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Workbench"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "a", WorkspaceID: "w", Title: "Review dependencies"},
			{ID: "b", WorkspaceID: "w", Title: "Export"},
			{ID: "c", WorkspaceID: "w", Title: "Release notes"},
		})
		s.SelectedWorkspaceID.Set("w")
		s.SelectedSessionID.Set("b")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.SplitPane.Set(state.PaneDiff)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, chat.NewConversationState(cx))
		return core.Group{documentTabs(cx, s, c), shortcuts.Bindings(s, func(id string) bool { return id == "split.close" && s.CloseShown() })}
	}, nsgotest.Size(900, 320), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	for i, want := range []struct{ selected, tabs string }{{"b", "abc"}, {"c", "ac"}, {"a", "a"}, {"a", "a"}} {
		app.Key("mod+w")
		app.Settle()
		app.Post(func() {
			if got := s.SelectedSessionID.GetUntracked(); got != want.selected || s.SplitPane.GetUntracked() != "" {
				t.Errorf("press %d selected %q with the split %q, want %q without one", i+1, got, s.SplitPane.GetUntracked(), want.selected)
			}
		})
		for _, id := range []string{"a", "b", "c"} {
			if app.Exists("id:session-tab-"+id) != strings.Contains(want.tabs, id) {
				t.Fatalf("press %d: tab %s disagrees with %q", i+1, id, want.tabs)
			}
		}
	}
	app.Post(func() {
		if s.CanCloseShown() {
			t.Error("the only tab keeps the key from the window")
		}
	})
}
