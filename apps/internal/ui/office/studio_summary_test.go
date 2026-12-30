//go:build !js

package office

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSummarizeOfficeCountsTheCostOfADay(t *testing.T) {
	now := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(40, now)
	// Clear seeded charges so we can assert exact day-window filtering on our own charges.
	for i := range items {
		if items[i].Studio != nil {
			items[i].Studio.Charges = nil
		}
	}
	// Add a replaced stopped attempt and a NativeSwarm closed member.
	items[5].Studio.Phase = "stopped"
	items[5].Status = protocol.BotItemNeedsYou
	items[6].Studio.Previous = items[5].ID
	items[7].Studio.Charges = []protocol.StudioCharge{
		{At: now.Add(-time.Hour), USD: 1.5},
		{At: now.Add(-48 * time.Hour), USD: 9.0},
	}
	got := summarizeOffice(items, bots, now)
	if got.cost != 1.5 {
		t.Fatalf("cost=%v, want 1.5", got.cost)
	}
	if got.staff == 0 || got.running+got.decisions+got.blocked == 0 {
		t.Fatalf("unexpected summary: %+v", got)
	}
}
