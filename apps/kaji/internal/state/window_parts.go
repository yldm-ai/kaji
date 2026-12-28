package state

import "github.com/nsgo-dev/nsgo/core"

// WindowPart is a part of the desktop window between which F6 moves the keyboard focus, except out of a terminal, whose program gets the key (terminal.leave). The shell gives it its view.
type WindowPart struct {
	View core.Ref
	last *core.Ref
}

// WindowParts are the parts in the order F6 goes through them. Page is the page of the destination on screen, which holds the last three.
type WindowParts struct {
	Sidebar, Page, Beside, Files, Terminals WindowPart
	// Main is what a workspace shows beside the last three.
	Main core.Ref
	// SidebarList is the list of the sidebar, whose keys walk its rows.
	SidebarList core.Ref
}

// FocusPart moves the keyboard focus to the next part of the window that shows, or to the one before with a step of -1. A part gets it where it had it last. The page starts in the message box of a conversation, the sidebar in its list, a terminal on its screen and any other part at its first control. It reports whether the focus moved.
func (sh *ShellUIState) FocusPart(step int) bool {
	cx, p := sh.app.Scope, &sh.Parts
	parts := []*WindowPart{&p.Sidebar, &p.Page, &p.Beside, &p.Files, &p.Terminals}
	at := -1
	for i, part := range parts {
		// The parts in the page come after it.
		if part.View.HoldsFocus() {
			at = i
		}
	}
	next := at
	if at >= 0 {
		parts[at].last = core.FocusedRef(cx)
	} else if step < 0 {
		next = 0
	}
	for range parts {
		next = (next + step + len(parts)) % len(parts)
		if next == at {
			return false
		}
		if sh.enterPart(parts[next]) {
			return true
		}
	}
	return false
}

func (sh *ShellUIState) enterPart(part *WindowPart) bool {
	app := sh.app
	if part.last != nil {
		if part.last.Focus(); part.last.HoldsFocus() {
			return true
		}
	}
	switch part {
	case &sh.Parts.Sidebar:
		if sh.Parts.SidebarList.Focus(); sh.Parts.SidebarList.HoldsFocus() {
			return true
		}
	case &sh.Parts.Page:
		if app.ActiveNav.GetUntracked() == NavWorkspace && app.SelectedWorkspaceID.GetUntracked() != "" && app.ActivePane.GetUntracked() == PaneChat {
			sh.FocusComposer.Set(true)
			return true
		}
		if core.MoveFocusWithin(app.Scope, &sh.Parts.Main, core.FocusDirNext, false) {
			return true
		}
	case &sh.Parts.Terminals:
		if d := app.TerminalDesk.GetUntracked(); d != nil && core.Untracked(app.Scope, app.DockVisible) {
			if _, ok := d.Focused(); ok {
				d.panes.Focus()
				return true
			}
		}
	}
	return core.MoveFocusWithin(app.Scope, &part.View, core.FocusDirNext, false)
}
