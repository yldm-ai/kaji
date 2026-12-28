package state

// The actions of reachShortcuts.
const (
	ActionFocusComposer  = "composer.focus"
	ActionDictate        = "voice.dictate"
	ActionSideChat       = "session.side_chat"
	ActionNewTitle       = "session.title"
	ActionUsage          = "usage.open"
	ActionExternalEditor = "workspace.editor"
	ActionBranches       = "workspace.branch"
)

// reachShortcuts reach what otherwise takes the pointer or the command center.
var reachShortcuts = []ShortcutAction{
	{ID: ActionUsage, Default: "mod+shift+i", Group: ShortcutGroupGeneral, Run: func(app *AppState) bool {
		app.UsageOpen.Set(true)
		return true
	}},
	{ID: ActionExternalEditor, Default: "mod+shift+o", Group: ShortcutGroupWorkspace, Live: func(app *AppState) bool {
		_, ok := app.PreferredEditor()
		return ok && inWorkspace(app)
	}, Run: func(app *AppState) bool {
		var ed ExternalEditor
		var ok bool
		app.Scope.Untrack(func() { ed, ok = app.PreferredEditor() })
		if ok {
			app.OpenWorkspaceIn(ed)
		}
		return ok
	}},
	{ID: ActionBranches, Default: "mod+shift+b", Group: ShortcutGroupWorkspace, Live: func(app *AppState) bool {
		st := app.CheckoutStatus.Get()
		return st != nil && st.Branch != "" && inWorkspace(app) && !app.SinglePane.Get()
	}, Run: func(app *AppState) bool {
		app.Shell.BranchMenuOpen.Set(true)
		return true
	}},
	{ID: ActionSideChat, Default: "mod+alt+s", Group: ShortcutGroupSession, Live: inSession, Run: func(app *AppState) bool {
		app.AskInSideChat()
		return true
	}},
	{ID: ActionNewTitle, Group: ShortcutGroupSession, Live: inSession, Run: func(app *AppState) bool {
		app.Titles.RegenerateSession(app.SelectedSessionID.GetUntracked())
		return true
	}},
	{ID: ActionFocusComposer, Default: "mod+i", Group: ShortcutGroupComposer, Live: inWorkspace, Run: func(app *AppState) bool {
		app.Shell.FocusComposer.Set(true)
		return true
	}},
	{ID: ActionDictate, Default: "mod+shift+l", Group: ShortcutGroupComposer, Live: inWorkspace, Run: func(app *AppState) bool {
		app.ToggleVoiceDictation(app.Scope)
		return true
	}},
}

// inWorkspace reports whether a workspace is on screen, and with it the composer (tracked).
func inWorkspace(app *AppState) bool {
	return app.ActiveNav.Get() == NavWorkspace && app.SelectedWorkspaceID.Get() != ""
}

func inSession(app *AppState) bool { return inWorkspace(app) && app.SelectedSessionID.Get() != "" }

// EditorReaches reports whether ed can open the active host's folders (tracked). Those of a remote host live on that machine, where only editors that open SSH folders get.
func (s *AppState) EditorReaches(ed ExternalEditor) bool {
	_, isSSH, remote := s.ActiveHostLocation()
	return !remote || isSSH && ed.SupportsRemoteSSH()
}

// PreferredEditor is the editor a workspace was last opened in, or the first installed one, among those that reach the active host's folders (tracked).
func (s *AppState) PreferredEditor() (ExternalEditor, bool) {
	if len(s.ExternalEditors) == 0 {
		return ExternalEditor{}, false
	}
	last := s.Shell.LastEditor.Get()
	var first ExternalEditor
	for _, ed := range s.ExternalEditors {
		if !s.EditorReaches(ed) {
			continue
		}
		if ed.ID == last {
			return ed, true
		}
		if first.ID == "" {
			first = ed
		}
	}
	return first, first.ID != ""
}

// OpenWorkspaceIn opens the selected workspace's folder in ed and remembers the choice for the key.
func (s *AppState) OpenWorkspaceIn(ed ExternalEditor) {
	s.Scope.Untrack(func() {
		ws := s.SelectedWorkspace()
		if ws == nil {
			return
		}
		var err error
		if t, isSSH, remote := s.ActiveHostLocation(); isSSH {
			err = OpenRemoteInExternalEditor(ed, t, ws.Cwd)
		} else if !remote {
			err = OpenInExternalEditor(ed, ws.Cwd)
		}
		if err != nil {
			s.NotifyError(err.Error())
			return
		}
		_ = s.Shell.LastEditor.Set(ed.ID)
	})
}
