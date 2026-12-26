package state

import "github.com/nsgo-dev/nsgo/core"

// Workbench reports whether the client is Kaji Desktop. Its wide window keeps the conversation in the middle: tools open in the split beside it and terminals in the dock below, where Kaji Studio shows a tool in the conversation's place.
func (s *AppState) Workbench() bool { return s.opts.Workbench }

// toolsBeside reports whether a tool opened now goes beside the conversation. A narrow window has the phone's pages.
func (s *AppState) toolsBeside() bool { return s.opts.Workbench && !s.CompactLayout.GetUntracked() }

// workbenchDock reports whether Kaji Desktop shows its terminals (tracked).
func (s *AppState) workbenchDock() bool { return s.opts.Workbench && s.DockVisible() }

// ShowPane shows pane k of the selected workspace where the client has its place for it.
func (s *AppState) ShowPane(k PaneKind) {
	if !s.toolsBeside() || !ToolPane(k) {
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

// PaneOpen reports whether pane k shows in the selected workspace, wherever the client puts it (tracked).
func (s *AppState) PaneOpen(k PaneKind) bool {
	return s.ActivePane.Get() == k || s.opts.Workbench && (s.SplitPane.Get() == k || k == PaneTerminal && s.DockVisible())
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
	s.ShowPane(k)
	return true
}

// KeepToolsBeside moves the tool a narrow window showed as its page beside the conversation, once the window is wide.
func (s *AppState) KeepToolsBeside() {
	if k := s.ActivePane.GetUntracked(); s.toolsBeside() && ToolPane(k) {
		s.Scope.Batch(func() {
			s.ActivePane.Set(PaneChat)
			s.ShowPane(k)
		})
	}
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
