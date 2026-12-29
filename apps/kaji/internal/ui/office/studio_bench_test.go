//go:build !js

package office

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/officefloor"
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

func TestPass15OfficeParity(t *testing.T) {
	// equalFloor compares Crews and CommandBeams by value rather than pointer identity.
	c1 := &[12]officefloor.Crew{{Room: "lobby", Phase: "reception"}}
	c2 := &[12]officefloor.Crew{{Room: "lobby", Phase: "reception"}}
	b1 := officefloor.NewCommandBeams(officefloor.CommandBeam{FromRoom: "lobby", ToRoom: "engineering"})
	b2 := officefloor.NewCommandBeams(officefloor.CommandBeam{FromRoom: "lobby", ToRoom: "engineering"})
	f1 := officefloor.Floor{Room: "lobby", Crews: c1, CommandBeams: b1}
	f2 := officefloor.Floor{Room: "lobby", Crews: c2, CommandBeams: b2}
	if !equalFloor(f1, f2) {
		t.Fatal("equalFloor should treat distinct equal Crews/CommandBeams pointers as equal")
	}
	c2[0].Phase = "idle"
	if equalFloor(f1, f2) {
		t.Fatal("equalFloor should detect Crew change")
	}
	c2[0].Phase = "reception"
	(*b2)[0].ToRoom = "ops"
	if equalFloor(f1, f2) {
		t.Fatal("equalFloor should detect CommandBeam change")
	}

	// summarizeOffice staff count matches officeRoster length.
	now := time.Date(2026, 12, 29, 14, 30, 0, 0, time.UTC)
	bots := []protocol.Bot{{ID: "b1", Name: "Mira"}, {ID: "b2", Name: "Ken"}}
	items := []protocol.BotItem{
		{
			ID: "m1", BotID: "b1", Status: protocol.BotItemClosed, UpdatedAt: now,
			Studio: &protocol.StudioMission{
				Room: "engineering", Phase: "review", Lead: "Mira",
				Charges: []protocol.StudioCharge{{USD: 0.25, At: now}, {USD: 0.50, At: now.Add(-48 * time.Hour)}},
				Hires:   []protocol.StudioHire{{EmployeeID: "emp-1", Role: "Dev", SessionID: "s1"}},
			},
		},
		{
			ID: "m2", BotID: "b2", Status: protocol.BotItemInProgress, UpdatedAt: now,
			Studio: &protocol.StudioMission{Room: "ops", Phase: "building", Lead: "Ken"},
		},
	}
	sum := summarizeOffice(items, bots, now)
	if want := len(officeRoster(items, bots)); sum.staff != want {
		t.Fatalf("summarizeOffice staff = %d, want %d", sum.staff, want)
	}
	if sum.today != 1 || sum.cost != 0.25 || sum.running != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	// drawOfficeTower renders all active floors and returns one band per floor.
	var plans floorPlans
	for i := range plans {
		plans[i] = [][4]float32{{0.1, 0.1, 0.4, 0.4}, {0.5, 0.2, 0.9, 0.8}}
	}
	var d core.Drawing
	bands := drawOfficeTower(&d, &plans, 0, 0, 520, 420, 1, protocol.StudioFloors, towerMotion{seconds: 1.2})
	if len(bands) != protocol.StudioFloors || len(d.Ops) == 0 {
		t.Fatalf("drawOfficeTower bands=%d ops=%d", len(bands), len(d.Ops))
	}
}
