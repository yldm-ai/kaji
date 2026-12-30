//go:build !js

package pages

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEarlierEmployeeOrdersAreTheNewestClosedOnes(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	items := []protocol.BotItem{
		{ID: "cur", BotID: "emp-1", Status: protocol.BotItemClosed, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "open", BotID: "emp-1", Status: protocol.BotItemInProgress, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "building"}},
		{ID: "other", BotID: "emp-2", Status: protocol.BotItemClosed, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "c1", BotID: "emp-1", Status: protocol.BotItemClosed, CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-30 * time.Minute), Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "c2", BotID: "emp-2", Status: protocol.BotItemClosed, CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute), Studio: &protocol.StudioMission{Phase: "review", Hires: []protocol.StudioHire{{EmployeeID: "emp-1"}}}},
		{ID: "c3", BotID: "emp-1", Status: protocol.BotItemClosed, CreatedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-20 * time.Minute), Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "c4", BotID: "emp-1", Status: protocol.BotItemClosed, CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-20 * time.Minute), Studio: &protocol.StudioMission{Phase: "review"}},
	}
	got := earlierEmployeeOrders(items, "emp-1", "cur", 3)
	// Expected: c2 (-10m), c4 (-20m, newer CreatedAt), c3 (-20m, older CreatedAt); c1 dropped by limit=3.
	want := []string{"c2", "c4", "c3"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d (%+v)", len(got), len(want), got)
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("slot %d: got %s, want %s", i, got[i].ID, id)
		}
	}
}
