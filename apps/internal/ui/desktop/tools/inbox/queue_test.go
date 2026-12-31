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
	if got := queue(rows, "CODEX shift"); len(got) != 1 || got[0].ServerID != "a" {
		t.Fatalf("provider search = %v", got)
	}
	all := queue(rows, "")
	counts := state.CountSessions(queue(rows, "shift"))
	if len(all) != 2 || all[0].ServerID != "b" || counts[state.SessionsNeedsInput] != 0 || counts[state.SessionsFailed] != 1 {
		t.Fatal(all)
	}
}
