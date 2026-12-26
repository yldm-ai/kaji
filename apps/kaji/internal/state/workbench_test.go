package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func newWorkbenchTestState(t *testing.T) *AppState {
	t.Helper()
	s := newPaneTestState(t)
	s.opts.Workbench = true
	if s.Shell.TerminalDock == nil {
		s.Shell.TerminalDock = core.NewSignal(s.Scope, "")
	}
	if s.Shell.FocusMode == nil {
		s.Shell.FocusMode = core.NewSignal(s.Scope, false)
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

func TestWorkbenchMovesThePageOfANarrowWindowAside(t *testing.T) {
	s := newWorkbenchTestState(t)
	s.CompactLayout.Set(true)
	s.ShowPane(PaneDiff)
	wantPanes(t, s, PaneDiff, "", PaneDiff)
	s.KeepToolsBeside()
	wantPanes(t, s, PaneDiff, "", PaneDiff)
	s.CompactLayout.Set(false)
	s.KeepToolsBeside()
	wantPanes(t, s, PaneChat, PaneDiff, PaneDiff)
}

func TestStudioShowsToolsInTheConversationsPlace(t *testing.T) {
	s := newPaneTestState(t)
	s.ShowPane(PaneEditor)
	s.ShowPane(PaneTerminal)
	wantPanes(t, s, PaneTerminal, "", PaneEditor, PaneTerminal)
}
