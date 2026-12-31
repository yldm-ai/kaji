package state

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// Workbench reports whether the client is Kaji Desktop. Its window keeps the conversation in the middle: tools open in the split beside it and terminals in the dock below, where Kaji Studio shows a tool in the conversation's place.
func (s *AppState) Workbench() bool { return s.workbench }

// UseWorkbench makes the window Kaji Desktop's. Its root calls it before anything shows.
func (s *AppState) UseWorkbench() {
	if s.workbench {
		return
	}
	s.workbench = true
	s.closedSessionTabs = core.NewSignalFunc(s.Scope, map[sessionTabKey]bool{}, maps.Equal)
	s.sessionTabs = core.NewSignalFunc(s.Scope, []string(nil), slices.Equal)
	// The key bindings follow this one, not each change of the session or its tabs.
	s.tabCloses = core.NewMemo(s.Scope, s.shownTabCloses)
}

// SetSessionTabs tells which session tabs Kaji Desktop shows, in the order of the strip, which excludes archived sessions, folded helpers and side chats.
func (s *AppState) SetSessionTabs(ids []string) { s.sessionTabs.Set(ids) }

// shownTabCloses reports whether the conversation that shows has a tab beside others (tracked).
func (s *AppState) shownTabCloses() bool {
	if s.SinglePane.Get() || s.ActiveNav.Get() != NavWorkspace || s.ActivePane.Get() != PaneChat {
		return false
	}
	tabs := s.sessionTabs.Get()
	return len(tabs) > 1 && slices.Contains(tabs, s.SelectedSessionID.Get())
}

// CanCloseShown reports whether CloseShown has something to close (tracked).
func (s *AppState) CanCloseShown() bool { return s.SplitOpen() || s.workbench && s.tabCloses.Get() }

// CloseShown closes the split, or without one the tab of the conversation that shows, and reports whether it closed something.
func (s *AppState) CloseShown() bool {
	if core.Untracked(s.Scope, s.SplitOpen) {
		return s.CloseSplit()
	}
	if !s.workbench || !s.tabCloses.GetUntracked() {
		return false
	}
	s.CloseSessionTabs(s.sessionTabs.GetUntracked(), s.SelectedSessionID.GetUntracked(), "")
	return true
}

type sessionTabKey struct{ host, workspace, session string }

func (s *AppState) tabKey(id string) sessionTabKey {
	return sessionTabKey{s.ActiveHostID.GetUntracked(), s.SelectedWorkspaceID.GetUntracked(), id}
}

// SessionTabClosed reports whether this window hid the tab. The sidebar still lists the session.
func (s *AppState) SessionTabClosed(id string) bool {
	return s.Workbench() && s.closedSessionTabs.Get()[sessionTabKey{s.ActiveHostID.Get(), s.SelectedWorkspaceID.Get(), id}]
}

func (s *AppState) reopenSessionTab(id string) {
	key := s.tabKey(id)
	closed := s.closedSessionTabs.GetUntracked()
	if closed[key] {
		next := maps.Clone(closed)
		delete(next, key)
		s.closedSessionTabs.Set(next)
	}
}

// CloseSessionTabs uses the strip's order, which excludes archived sessions, folded helpers and side chats. An empty side closes just the named tab.
func (s *AppState) CloseSessionTabs(visible []string, id, side string) {
	i := slices.Index(visible, id)
	if !s.Workbench() || i < 0 {
		return
	}
	removed := []string{id}
	if side != "" {
		removed = sideOf(visible, id, side)
	}
	if len(removed) == 0 {
		return
	}
	closed := maps.Clone(s.closedSessionTabs.GetUntracked())
	for _, target := range removed {
		closed[s.tabKey(target)] = true
	}
	s.Scope.Batch(func() {
		s.closedSessionTabs.Set(closed)
		if slices.Contains(removed, s.SelectedSessionID.GetUntracked()) {
			// Selecting the split's session would swap the closed conversation into the split.
			next := id
			split := ""
			if s.SplitPane.GetUntracked() == PaneSessionChat {
				split = s.SplitSessionID.GetUntracked()
			}
			if side == "" || next == split {
				next = ""
				for _, candidate := range visible[i+1:] {
					if candidate != split && !closed[s.tabKey(candidate)] {
						next = candidate
						break
					}
				}
				for j := i - 1; next == "" && j >= 0; j-- {
					if visible[j] != split && !closed[s.tabKey(visible[j])] {
						next = visible[j]
					}
				}
			}
			if next == "" {
				s.StartNewSessionDraft()
			} else {
				s.SelectSession(next)
			}
		}
	})
}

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

// revealTool shows the workspace, whose tool the user opened from somewhere else. A tool that opens by itself, as when a session uses the browser, leaves the user where they are.
func (s *AppState) revealTool() {
	if s.Shell != nil && s.Shell.RevealTool != nil {
		s.Shell.RevealTool()
	}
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

// leaveConversation takes the keyboard from the conversation as a key opens a pane beside it, so that pane's keys work at once: with the keyboard still in the composer, Review's mod+enter would send the message being written instead of the notes.
func (s *AppState) leaveConversation() {
	if !s.workbench || !s.Shell.Parts.Main.HoldsFocus() {
		return
	}
	if f := core.FocusedRef(s.Scope); f != nil {
		f.Blur()
	}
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
