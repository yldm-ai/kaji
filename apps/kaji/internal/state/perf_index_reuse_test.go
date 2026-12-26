package state

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A list that is gone gives its memory to the next one of its size. An index that knew it by that address alone took the next list for the same and did not find what is in it, so an update of a session added it a second time.
func TestAnIndexTellsANewListFromAFreedOne(t *testing.T) {
	var sessions, workspaces idIndex
	for i := range 300 {
		id := fmt.Sprintf("s%d", i)
		if got := sessions.findSession([]protocol.SessionSnapshot{{ID: id}}, id); got != 0 {
			t.Fatalf("session %s of list %d is at %d, want 0", id, i, got)
		}
		if got := workspaces.findWorkspace([]protocol.Workspace{{ID: id}}, id); got != 0 {
			t.Fatalf("workspace %s of list %d is at %d, want 0", id, i, got)
		}
		runtime.GC()
	}
}
