//go:build !js

package office

import (
	"fmt"
	"testing"
	"time"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkStudioWallSnapshot1000 measures wallSnapshot aggregation over 1,000 Studio mission items.
func BenchmarkStudioWallSnapshot1000(b *testing.B) {
	now := time.Now()
	items := make([]protocol.BotItem, 1000)
	for i := range items {
		st := protocol.BotItemInProgress
		phase := "building"
		if i%3 == 0 {
			st = protocol.BotItemClosed
			phase = "review"
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("item-%04d", i),
			Status:    st,
			CreatedAt: now.Add(-time.Duration(i%14) * 24 * time.Hour),
			UpdatedAt: now.Add(-time.Duration(i%10) * 24 * time.Hour),
			Studio: &protocol.StudioMission{
				Room:  companydata.Rooms[i%len(companydata.Rooms)].ID,
				Phase: phase,
				Charges: []protocol.StudioCharge{
					{USD: 0.05, At: now},
				},
			},
		}
	}
	prof := protocol.StudioProfile{Floors: protocol.StudioFloors}
	prefs := companydata.OfficeFloors{}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ws := wallSnapshot(items, prefs, prof, officeSummary{}, now)
		if len(ws.all) != 1000 {
			b.Fatalf("got %d items", len(ws.all))
		}
	}
}

func TestWallSnapshotParity(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// wallSnapshot ordering parity and pointer helpers.
	items := []protocol.BotItem{
		{ID: "i1", Status: protocol.BotItemInProgress, CreatedAt: now, UpdatedAt: now, Studio: &protocol.StudioMission{Room: companydata.Rooms[0].ID, Phase: "building", Level: 1}},
		{ID: "i2", Status: protocol.BotItemClosed, CreatedAt: now.Add(time.Minute), UpdatedAt: now, Studio: &protocol.StudioMission{Room: companydata.Rooms[0].ID, Phase: "review"}},
		{ID: "i3", Status: protocol.BotItemNeedsYou, CreatedAt: now, UpdatedAt: now.Add(time.Second), Studio: &protocol.StudioMission{Room: companydata.Rooms[0].ID, Phase: "review", Upper: true}},
	}
	prefs := companydata.OfficeFloors{}
	for i := range items {
		if got, want := companydata.OfficePriorityPtr(&items[i]), companydata.OfficePriority(items[i]); got != want {
			t.Errorf("officePriorityPtr(%s) = %d, want %d", items[i].ID, got, want)
		}
		if got, want := prefs.LevelForPtr(&items[i]), prefs.LevelFor(items[i]); got != want {
			t.Errorf("levelForPtr(%s) = %d, want %d", items[i].ID, got, want)
		}
	}
	ws := wallSnapshot(items, prefs, protocol.StudioProfile{Floors: protocol.StudioFloors}, officeSummary{}, now)
	if len(ws.all) != 3 || ws.all[0].ID != "i3" || ws.all[1].ID != "i2" || ws.all[2].ID != "i1" {
		t.Fatalf("wallSnapshot order = [%s %s %s], want [i3 i2 i1]", ws.all[0].ID, ws.all[1].ID, ws.all[2].ID)
	}
}
