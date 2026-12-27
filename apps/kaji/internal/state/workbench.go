package state

import "github.com/nsgo-dev/nsgo/core"

// Workbench reports whether the client is Kaji Desktop. Its window keeps the conversation in the middle: tools open in the split beside it and terminals in the dock below, where Kaji Studio shows a tool in the conversation's place.
func (s *AppState) Workbench() bool { return s.workbench }

// UseWorkbench makes the window Kaji Desktop's. Its root calls it before anything shows.
func (s *AppState) UseWorkbench() { s.workbench = true }

// workbenchDock reports whether Kaji Desktop shows its terminals (tracked).
func (s *AppState) workbenchDock() bool { return s.workbench && s.DockVisible() }

// ShowPane shows pane k of the selected workspace where the client has its place for it.
func (s *AppState) ShowPane(k PaneKind) {
	if !s.workbench || !ToolPane(k) {
		s.ActivePane.Set(k)
		return
	}
	s.Scope.Batch(func() {
		// Focus mode hides the dock, and a tool that is asked for should show.
		if k == PaneTerminal {
			if s.Shell.FocusMode.GetUntracked() {
				s.Shell.ToggleFocusMode()
			}
			s.Shell.TerminalDock.Set(s.SelectedWorkspaceID.GetUntracked())
			return
		}
		if s.SplitPane.GetUntracked() != k {
			s.CloseSplit()
			s.SplitPane.Set(k)
			if k == PaneDiff {
				// Half the window is too narrow for two columns of code.
				s.DiffUnified.Set(true)
			}
		}
	})
}

// leaveTerminal takes the keyboard from the terminal that has it, as the user opens something else, and reports whether one had it. The dock keeps its terminals on screen, and a terminal with the keyboard takes keys such as Control+K from the app.
func (s *AppState) leaveTerminal() bool {
	if !s.workbench || s.FocusedTerminalID.GetUntracked() == "" {
		return false
	}
	if f := core.FocusedRef(s.Scope); f != nil {
		f.Blur()
	}
	return true
}

// PaneOpen reports whether pane k shows in the selected workspace, wherever the client puts it (tracked).
func (s *AppState) PaneOpen(k PaneKind) bool {
	return s.ActivePane.Get() == k || s.workbench && (s.SplitPane.Get() == k || k == PaneTerminal && s.DockVisible())
}

// toggleBeside shows tool k, or closes it when it shows already.
func (s *AppState) toggleBeside(k PaneKind) bool {
	if s.ActiveNav.GetUntracked() == NavWorkspace && core.Untracked(s.Scope, func() bool { return s.PaneOpen(k) }) {
		if k == PaneTerminal {
			s.Shell.TerminalDock.Set("")
		} else {
			s.SplitPane.Set("")
		}
		return true
	}
	s.ActiveNav.Set(NavWorkspace)
	if k != PaneTerminal {
		s.leaveTerminal()
	}
	s.ShowPane(k)
	return true
}

// BesideTools are the tools with a tab beside the conversation (tracked). Terminals have the dock.
func (s *AppState) BesideTools() []PaneKind {
	var out []PaneKind
	for _, k := range s.OpenToolPanes.Get() {
		if k != PaneTerminal {
			out = append(out, k)
		}
	}
	return out
}
