package inbox

import (
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
)

func TestQueueIncludesRequestsBeforeErrors(t *testing.T) {
	rows := []state.SessionEntry{
		{ID: "same", HostName: "Shift", Provider: "codex", ServerID: "a", State: protocol.HookStateFailed},
		{ID: "same", ServerID: "b", Title: "Review", State: protocol.HookStateNeedsInput},
		{ID: "ghost", ServerID: "c", Title: "Idle", State: protocol.HookStateWaitingInput},
		{ID: "busy", State: protocol.HookStateDone},
	}
	if got := queue(rows, state.SessionsAll, "CODEX"); len(got) != 1 || got[0].ServerID != "a" {
		t.Fatalf("provider search = %v", got)
	}
	all := queue(rows, state.SessionsAll, "")
	if len(all) != 2 || all[0].ServerID != "b" || len(queue(rows, state.SessionsNeedsInput, "shift")) != 0 || len(queue(rows, state.SessionsFailed, "SHIFT")) != 1 {
		t.Fatal(all)
	}
}
