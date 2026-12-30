//go:build !js

package office

import (
	"fmt"
	"slices"
	"testing"
	"time"

	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass21SummarizeOfficeAndSwarmWingsParity(t *testing.T) {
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

	hires := make([]protocol.StudioHire, 16)
	tasks := make([]protocol.StudioTask, 16)
	for i := range 16 {
		name := fmt.Sprintf("Dev %d", i)
		if i == 0 {
			name = "#01"
		}
		hires[i] = protocol.StudioHire{
			EmployeeID: fmt.Sprintf("emp-%02d", i),
			Name:       name,
			Role:       "backend",
			Group:      fmt.Sprintf("g-%d", i%4),
			SessionID:  fmt.Sprintf("se-%02d", i),
		}
		tasks[i] = protocol.StudioTask{
			EmployeeID: hires[i].EmployeeID,
			SessionID:  hires[i].SessionID,
			Status:     "running",
		}
	}
	it := protocol.BotItem{
		ID:     "m-1",
		Number: 3,
		Studio: &protocol.StudioMission{NativeSwarm: true, Level: 1, Hires: hires, Tasks: tasks},
	}
	wings := swarmWings(it.Studio, len(hires))
	if len(wings) == 0 {
		t.Fatal("expected wings")
	}
	crews := wingCrews(it, wings[0], func(r companydata.StudioRoom) string { return r.ID })
	foundHire0 := false
	for i := range crews {
		for seat := range crews[i].Names {
			if crews[i].Names[seat] == "01 · backend" {
				foundHire0 = true
			}
		}
	}
	if !foundHire0 {
		t.Fatal("expected #01 hire to fall back to role name '01 · backend'")
	}
	_ = slices.Equal([]int{1}, []int{1})
}
