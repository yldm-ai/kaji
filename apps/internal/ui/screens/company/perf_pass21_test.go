//go:build !js

package company

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass21BuildControlRosterTieBreakingParity(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	staff := []protocol.StudioEmployee{
		{ID: "emp-1", Name: "Alice", Room: "engineering", Level: 0, Seat: 0, Provider: "claude"},
	}
	// Two equal-priority, equal-UpdatedAt items: newer CreatedAt must win (matching OfficeItems order).
	items := []protocol.BotItem{
		{
			ID: "m-older-created", BotID: "emp-1", Title: "Older Created",
			Status: protocol.BotItemInProgress, CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now,
			Studio: &protocol.StudioMission{Phase: "building", Lead: "Alice", Room: "engineering"},
		},
		{
			ID: "m-newer-created", BotID: "emp-1", Title: "Newer Created",
			Status: protocol.BotItemInProgress, CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now,
			Studio: &protocol.StudioMission{Phase: "building", Lead: "Alice", Room: "engineering"},
		},
	}
	got := BuildControlRoster(staff, items, nil, nil, OfficeFloors{}, protocol.StudioFloors, now)
	if len(got) != 1 || got[0].MissionID != "m-newer-created" {
		t.Fatalf("got %+v, want MissionID=m-newer-created", got)
	}
}
