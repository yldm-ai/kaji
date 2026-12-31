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

func TestActivityIncludesRecentFailuresOnce(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	q := activityQueue([]protocol.SessionSnapshot{
		{ID: "old", Status: protocol.SessionStatusError, UpdatedAt: time.Unix(5, 0)},
		{ID: "run", Status: protocol.SessionStatusRunning},
		{ID: "ask", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: "permission:edit"},
		{ID: "reset", Status: protocol.SessionStatusError, UsageLimit: &protocol.SessionUsageLimit{ResetAt: &reset, AutoResume: true, Mode: protocol.UsageResumeContinue}},
		{ID: "new", Status: protocol.SessionStatusError, UpdatedAt: time.Unix(10, 0)},
		{ID: "archived", Status: protocol.SessionStatusError, Archived: true},
	})
	if len(q.tasks) != 4 || q.waiting != 1 || q.failed != 2 {
		t.Fatalf("unexpected activity: %d tasks, %d waiting, %d failed", len(q.tasks), q.waiting, q.failed)
	}
	for i, id := range []string{"ask", "run", "new", "old"} {
		if got := q.tasks[i].ID; got != id {
			t.Errorf("task %d = %s, want %s", i, got, id)
		}
	}
}
