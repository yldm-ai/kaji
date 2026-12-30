package ops

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestActivityQueue(t *testing.T) {
	older, newer := time.Unix(10, 0), time.Unix(20, 0)
	prompt := func(id string, at *time.Time) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, ActiveTurnID: id, AttentionRequired: true, AttentionReason: "permission:edit", AttentionTimestamp: at}
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "active", ActiveTurnID: "turn"}, prompt("unknown", nil), prompt("second", &newer),
		{ID: "archived", Archived: true, ActiveTurnID: "old"}, prompt("first", &older), {ID: "finished"},
	}
	queue := activityQueue(sessions)
	if queue.waiting != 3 || len(queue.tasks) != 4 {
		t.Fatalf("got %d waiting, %d total", queue.waiting, len(queue.tasks))
	}
	for i, id := range []string{"first", "second", "unknown", "active"} {
		if got := queue.tasks[i].ID; got != id {
			t.Fatalf("row %d = %q, want %q", i, got, id)
		}
	}
	if sessions[0].ID != "active" {
		t.Fatal("mutated the host session list")
	}
}
