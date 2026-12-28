package state

import (
	"context"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// selectedWorkspaces are the workspaces of the sidebar selection that still exist (tracked).
func (sh *ShellUIState) selectedWorkspaces() []protocol.Workspace {
	ids := sh.SelectedWorkspaceIDs.Get()
	var out []protocol.Workspace
	for _, w := range sh.app.Workspaces.Get() {
		if slices.Contains(ids, w.ID) {
			out = append(out, w)
		}
	}
	return out
}

// SelectionPinned reports whether every selected workspace is pinned (tracked).
func (sh *ShellUIState) SelectionPinned() bool {
	selected := sh.selectedWorkspaces()
	return len(selected) > 0 && !slices.ContainsFunc(selected, func(w protocol.Workspace) bool { return !w.Pinned })
}

// ToggleSelectionPin pins the selected workspaces, or unpins them when all are pinned.
func (sh *ShellUIState) ToggleSelectionPin() {
	sh.app.Scope.Untrack(func() {
		pin := !sh.SelectionPinned()
		var ids []string
		for _, w := range sh.selectedWorkspaces() {
			if w.Pinned != pin {
				ids = append(ids, w.ID)
			}
		}
		sh.app.forWorkspaces(ids, func(ctx context.Context, cl *client.Client, id string) error {
			_, err := cl.PinWorkspace(ctx, id, pin)
			return err
		})
	})
}

// SelectionUnread are the selected workspaces with a finish or an error the user has not read (tracked).
func (sh *ShellUIState) SelectionUnread() []string {
	return sh.selectionWith(func(a protocol.SessionSnapshot) bool {
		return a.AttentionRequired && protocol.AttentionKind(a.AttentionReason) != protocol.AttentionPermission
	})
}

// SelectionRead are the selected workspaces whose latest turn can be marked as unread again, as MarkWorkspaceUnread does (tracked).
func (sh *ShellUIState) SelectionRead() []string {
	unread := sh.SelectionUnread()
	return slices.DeleteFunc(sh.selectionWith(func(a protocol.SessionSnapshot) bool {
		return !a.AttentionRequired && a.ParentSessionID == "" && (a.Status == protocol.SessionStatusIdle || a.Status == protocol.SessionStatusClosed || a.Status == protocol.SessionStatusError)
	}), func(id string) bool { return slices.Contains(unread, id) })
}

// selectionWith are the selected workspaces with a session that waits for no answer and that match takes (tracked).
func (sh *ShellUIState) selectionWith(match func(protocol.SessionSnapshot) bool) []string {
	has := map[string]bool{}
	for _, a := range sh.app.Sessions.Get() {
		if !a.Archived && len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0 && match(a) {
			has[a.WorkspaceID] = true
		}
	}
	var ids []string
	for _, w := range sh.selectedWorkspaces() {
		if !w.Archived && has[w.ID] {
			ids = append(ids, w.ID)
		}
	}
	return ids
}

// MarkSelectionRead clears the unread finishes and errors of the selected workspaces.
func (sh *ShellUIState) MarkSelectionRead() {
	sh.app.Scope.Untrack(func() {
		sh.app.forWorkspaces(sh.SelectionUnread(), func(ctx context.Context, cl *client.Client, id string) error {
			_, err := cl.ClearWorkspaceAttention(ctx, id)
			return err
		})
	})
}

// MarkSelectionUnread brings back the unread state of the selected workspaces.
func (sh *ShellUIState) MarkSelectionUnread() {
	sh.app.Scope.Untrack(func() {
		sh.app.forWorkspaces(sh.SelectionRead(), func(ctx context.Context, cl *client.Client, id string) error {
			_, err := cl.MarkWorkspaceUnread(ctx, id)
			return err
		})
	})
}

// SelectionLabeled reports whether every selected workspace has the label (tracked).
func (sh *ShellUIState) SelectionLabeled(labelID string) bool {
	selected := sh.selectedWorkspaces()
	return len(selected) > 0 && !slices.ContainsFunc(selected, func(w protocol.Workspace) bool { return !slices.Contains(w.LabelIDs, labelID) })
}

// ToggleSelectionLabel puts the label on the selected workspaces, or takes it off when all have it.
func (sh *ShellUIState) ToggleSelectionLabel(labelID string) {
	sh.app.Scope.Untrack(func() {
		on := !sh.SelectionLabeled(labelID)
		for _, w := range sh.selectedWorkspaces() {
			sh.app.ToggleWorkspaceLabel(w.ID, labelID, on)
		}
	})
}

// SelectedIDs are the selected workspaces that still exist (tracked).
func (sh *ShellUIState) SelectedIDs() []string {
	var ids []string
	for _, w := range sh.selectedWorkspaces() {
		ids = append(ids, w.ID)
	}
	return ids
}

// SelectionInTopic reports whether every selected workspace has the topic, "" for none (tracked).
func (sh *ShellUIState) SelectionInTopic(topic string) bool {
	selected := sh.selectedWorkspaces()
	return len(selected) > 0 && !slices.ContainsFunc(selected, func(w protocol.Workspace) bool { return w.Topic != topic })
}

// forWorkspaces runs do for each workspace, one after the other, and shows the first error. The daemon's events bring the new state.
func (s *AppState) forWorkspaces(ids []string, do func(ctx context.Context, cl *client.Client, workspaceID string) error) {
	cl := s.Client()
	if cl == nil || len(ids) == 0 {
		return
	}
	go func() {
		var failed error
		for _, id := range ids {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			if err := do(ctx, cl, id); err != nil && failed == nil {
				failed = err
			}
			cancel()
		}
		if failed != nil {
			s.Scope.Post(func() { s.NotifyError(failed.Error()) })
		}
	}()
}
