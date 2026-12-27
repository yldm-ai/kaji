package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func newWorkbenchTestState(t *testing.T) *AppState {
	t.Helper()
	s := newPaneTestState(t)
	s.UseWorkbench()
	if s.Shell.TerminalDock == nil {
		s.Shell.TerminalDock = core.NewSignal(s.Scope, "")
	}
	if s.Shell.FocusMode == nil {
		s.Shell.FocusMode = core.NewSignal(s.Scope, false)
	}
	if s.FocusedTerminalID == nil {
		s.FocusedTerminalID = core.NewSignal(s.Scope, "")
	}
	return s
}

func TestWorkbenchOpensToolsBesideTheConversation(t *testing.T) {
	s := newWorkbenchTestState(t)
	dock := func() bool { return s.Shell.TerminalDock.GetUntracked() == s.SelectedWorkspaceID.GetUntracked() }
	s.ShowPane(PaneEditor)
	wantPanes(t, s, PaneChat, PaneEditor, PaneEditor)
	s.OpenPane(PaneDiff)
	wantPanes(t, s, PaneChat, PaneDiff, PaneEditor, PaneDiff)
	// The terminal lies below and leaves the tool where it is.
	s.ShowPane(PaneTerminal)
	wantPanes(t, s, PaneChat, PaneDiff, PaneEditor, PaneDiff)
	if !dock() {
		t.Fatal("the terminal did not open below")
	}
	s.Shell.TogglePane(PaneDiff)
	wantPanes(t, s, PaneChat, "", PaneEditor, PaneDiff)
	s.Shell.TogglePane(PaneDiff)
	wantPanes(t, s, PaneChat, PaneDiff, PaneEditor, PaneDiff)
	s.Shell.CloseToolPane(PaneDiff)
	wantPanes(t, s, PaneChat, "", PaneEditor)
	// The conversation itself stays where it is.
	s.ShowPane(PaneChat)
	wantPanes(t, s, PaneChat, "", PaneEditor)
}

// Each workspace keeps its terminals below the conversation as they were left, over a look at another workspace, at Settings and into the next start.
func TestWorkbenchKeepsTheTerminalsOfEachWorkspace(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	app.Post(s.UseWorkbench)
	shown := func(want bool, when string) {
		t.Helper()
		app.Settle()
		var got bool
		app.Post(func() { got = core.Untracked(s.Scope, s.DockVisible) })
		app.Settle()
		if got != want {
			t.Fatalf("the terminals show: %v, %s", got, when)
		}
	}
	app.Post(func() { s.SelectWorkspace("a") })
	shown(false, "before they were opened")
	app.Post(func() { s.ShowPane(PaneTerminal) })
	shown(true, "after they were opened")
	app.Post(func() { s.ActiveNav.Set(NavSettings) })
	app.Settle()
	app.Post(func() { s.ActiveNav.Set(NavWorkspace) })
	shown(true, "back from Settings")
	app.Post(func() { s.SelectWorkspace("b") })
	shown(false, "in a workspace where they were not opened")
	app.Post(func() { s.ShowPane(PaneTerminal) })
	shown(true, "in the second workspace")
	app.Post(func() { s.Shell.ToggleTerminalDock() })
	shown(false, "after they were hidden there")
	app.Post(func() { s.SelectWorkspace("a") })
	shown(true, "back in the first workspace")
	app.Post(func() {
		layouts := s.Shell.WorkspaceLayouts.GetUntracked()
		if !layouts[s.Shell.layoutKey("a")].Dock || layouts[s.Shell.layoutKey("b")].Dock {
			t.Errorf("the next start shows %+v", layouts)
		}
	})
	app.Settle()
}

func TestStudioShowsToolsInTheConversationsPlace(t *testing.T) {
	s := newPaneTestState(t)
	s.ShowPane(PaneEditor)
	s.ShowPane(PaneTerminal)
	wantPanes(t, s, PaneTerminal, "", PaneEditor, PaneTerminal)
}
