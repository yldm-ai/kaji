package shell

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAttentionIsNotAStoredStatus(t *testing.T) {
	c := protocol.BoardCard{Status: protocol.BoardInProgress, NeedsYou: true}
	if laneOf(c, nil) != waiting {
		t.Fatal("approval buried in running tasks")
	}
	a := &protocol.SessionSnapshot{}
	if laneOf(c, a) != string(protocol.BoardInProgress) {
		t.Fatal("stale attention won over the answered session")
	}
	c.NeedsYou = false
	a.PendingPermissions = []protocol.SessionPermissionRequest{{}}
	if laneOf(c, a) != waiting {
		t.Fatal("live permission missed before board refresh")
	}
	if laneOf(c, nil) != string(protocol.BoardInProgress) {
		t.Fatal("answered task stayed in attention")
	}
	c.Status = protocol.BoardTodo
	c.Error = "could not start"
	if laneOf(c, nil) != waiting {
		t.Fatal("failed start not surfaced")
	}
	c.Status = protocol.BoardDone
	if laneOf(c, nil) != string(protocol.BoardDone) {
		t.Fatal("stale error reopened completed work")
	}
}
