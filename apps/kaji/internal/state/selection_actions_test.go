package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the menu of several selected workspaces offers follows what they have.
func TestSelectionActions(t *testing.T) {
	s := NewMobileTestState(t)
	cx := s.Scope
	s.Workspaces = core.NewSignalFunc(cx, []protocol.Workspace{
		{ID: "a", Pinned: true, LabelIDs: []string{"x"}},
		{ID: "b", LabelIDs: []string{"x", "y"}},
		{ID: "c"},
		{ID: "gone", Archived: true},
	}, nil)
	s.Sessions = core.NewSignalFunc(cx, []protocol.SessionSnapshot{
		{ID: "1", WorkspaceID: "a", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished},
		{ID: "2", WorkspaceID: "a", Status: protocol.SessionStatusIdle},
		{ID: "3", WorkspaceID: "b", Status: protocol.SessionStatusIdle},
		{ID: "4", WorkspaceID: "c", Status: protocol.SessionStatusRunning},
		{ID: "5", WorkspaceID: "gone", Status: protocol.SessionStatusIdle},
	}, nil)
	sh := s.Shell
	sh.SelectedWorkspaceIDs = core.NewSignalFunc(cx, []string(nil), nil)
	cx.Untrack(func() {
		if sh.SelectionPinned() || sh.SelectionLabeled("x") || len(sh.SelectionUnread()) > 0 {
			t.Error("nothing is selected")
		}
		sh.SelectedWorkspaceIDs.Set([]string{"c", "b", "a", "gone", "missing"})
		if got := sh.SelectionUnread(); !slices.Equal(got, []string{"a"}) {
			t.Errorf("unread = %v", got)
		}
		if got := sh.SelectionRead(); !slices.Equal(got, []string{"b"}) {
			t.Errorf("read = %v", got)
		}
		if sh.SelectionPinned() || sh.SelectionLabeled("x") {
			t.Error("c is not pinned and has no label")
		}
		sh.SelectedWorkspaceIDs.Set([]string{"a", "b"})
		if !sh.SelectionLabeled("x") || sh.SelectionLabeled("y") || sh.SelectionPinned() {
			t.Error("both have x, only b has y, only a is pinned")
		}
		sh.SelectedWorkspaceIDs.Set([]string{"a"})
		if !sh.SelectionPinned() {
			t.Error("a is pinned")
		}
	})
}
