package shell

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAttentionIsNotAStoredStatus(t *testing.T) {
	c := protocol.BoardCard{Status: protocol.BoardInProgress, NeedsYou: true}
	if laneOf(c) != waiting {
		t.Fatal("approval buried in running tasks")
	}
	c.NeedsYou = false
	if laneOf(c) != string(protocol.BoardInProgress) {
		t.Fatal("answered task stayed in attention")
	}
	c.Status = protocol.BoardTodo
	c.Error = "could not start"
	if laneOf(c) != waiting {
		t.Fatal("failed start not surfaced")
	}
	c.Status = protocol.BoardDone
	if laneOf(c) != string(protocol.BoardDone) {
		t.Fatal("stale error reopened completed work")
	}
}
