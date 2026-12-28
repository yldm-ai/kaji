//go:build !js && !android

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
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
}
