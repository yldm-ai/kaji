package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The board follows the projects there are: a picked project that was deleted, or one of the computer that the app left, has no board to show.
func TestBoardOfAProjectThatIsGone(t *testing.T) {
	s, _, _ := newDoneTest(t, protocol.PermWorkspaceWrite)
	current := func() string { return core.Untracked(s.Scope, s.Boards.CurrentProjectID) }
	s.SelectedWorkspaceID.Set("")
	s.Projects.Set([]protocol.Project{{ID: "site"}, {ID: "shop"}})
	s.Boards.ProjectID.Set("shop")
	s.Boards.BoardID.Set("shop-board")
	if got := current(); got != "shop" {
		t.Fatalf("the picked project shows as %q", got)
	}
	s.Projects.Set([]protocol.Project{{ID: "site"}})
	if got := current(); got != "site" {
		t.Errorf("a deleted project still shows as %q", got)
	}

	s.clearHostChoices()
	if s.Boards.ProjectID.GetUntracked() != "" || s.Boards.BoardID.GetUntracked() != "" {
		t.Error("the next computer is asked for the board of the one before")
	}
}
