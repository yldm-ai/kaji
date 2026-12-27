//go:build !js

package company

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass9ControlRosterAndOfficeQueueParity(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	staff := []protocol.StudioEmployee{
		{ID: "emp-1", Name: "Mira", Room: "product", Level: 0, Seat: 0, Provider: "claude"},
		{ID: "emp-2", Name: "Ken", Room: "engineering", Level: 0, Seat: 1, Provider: "codex"},
	}
	bots := []protocol.Bot{
		{ID: "emp-1", Name: "Mira", HomeSessionID: "sess-1", Provider: "claude"},
		{ID: "bot-rest", Name: "Helper", HomeSessionID: "sess-bot", Provider: "gemini"},
	}
	items := []protocol.BotItem{
		{
			ID:        "it-stopped",
			BotID:     "emp-1",
			SessionID: "sess-1",
			Title:     "Old attempt",
			Status:    protocol.BotItemNeedsYou,
			CreatedAt: now.Add(-2 * time.Hour),
			UpdatedAt: now.Add(-2 * time.Hour),
			Studio:    &protocol.StudioMission{Room: "product", Phase: "stopped", Lead: "Mira"},
		},
		{
			ID:        "it-retry",
			BotID:     "emp-1",
			SessionID: "sess-1",
			Title:     "Retry attempt",
			Status:    protocol.BotItemInProgress,
			CreatedAt: now.Add(-time.Hour),
			UpdatedAt: now.Add(-time.Minute),
			Studio:    &protocol.StudioMission{Room: "product", Phase: "building", Lead: "Mira", Previous: "it-stopped"},
		},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "sess-1", Title: "Mission work", Status: protocol.SessionStatusRunning, Provider: "claude", UpdatedAt: now},
		{ID: "sess-bot", Title: "Resting bot", Status: protocol.SessionStatusIdle, Provider: "gemini", UpdatedAt: now},
		{ID: "sess-standalone", Title: "Standalone fix", Status: protocol.SessionStatusRunning, Provider: "codex", UpdatedAt: now},
	}

	// OfficeItems orders newest CreatedAt first; OfficeQueue drops stopped attempt replaced by retry.
	ordered := OfficeItems(items, "")
	if len(ordered) != 2 || ordered[0].ID != "it-retry" || ordered[1].ID != "it-stopped" {
		t.Fatalf("OfficeItems = %+v", ordered)
	}
	q := OfficeQueue(ordered)
	if len(q) != 1 || q[0].ID != "it-retry" {
		t.Fatalf("OfficeQueue = %+v, want only it-retry", q)
	}

	roster1 := BuildControlRoster(staff, items, bots, sessions, OfficeFloors{}, 2, now)
	roster2 := BuildControlRoster(staff, items, bots, sessions, OfficeFloors{}, 2, now)
	if len(roster1) != 4 {
		t.Fatalf("BuildControlRoster len = %d, want 4", len(roster1))
	}
	if !equalControlEmployees(roster1, roster2) {
		t.Fatal("equalControlEmployees returned false for identical rosters")
	}
	roster2[0].TaskLabel = "Changed"
	if equalControlEmployees(roster1, roster2) {
		t.Fatal("equalControlEmployees returned true after TaskLabel mutation")
	}
}
