//go:build !js

package office

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/officefloor"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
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

func seedStudioItems(n int, now time.Time) ([]protocol.BotItem, []protocol.Bot, []protocol.SessionSnapshot) {
	bots := make([]protocol.Bot, 16)
	for i := range bots {
		bots[i] = protocol.Bot{ID: fmt.Sprintf("bot-%02d", i), Name: fmt.Sprintf("Lead %02d", i)}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		st := protocol.SessionStatusIdle
		if i%5 == 0 {
			st = protocol.SessionStatusRunning
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:        fmt.Sprintf("se-%04d", i),
			Status:    st,
			UpdatedAt: now.Add(-time.Duration(i) * time.Second),
		}
	}
	items := make([]protocol.BotItem, n)
	for i := range items {
		st := protocol.BotItemInProgress
		phase := "building"
		if i%3 == 0 {
			st = protocol.BotItemClosed
			phase = "review"
		}
		bot := bots[i%len(bots)]
		roomID := companydata.Rooms[i%len(companydata.Rooms)].ID
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("item-%04d", i),
			BotID:     bot.ID,
			Number:    i + 1,
			Title:     fmt.Sprintf("Implement subsystem %04d", i),
			Status:    st,
			SessionID: sessions[i%len(sessions)].ID,
			CreatedAt: now.Add(-time.Duration(i%14) * 24 * time.Hour),
			UpdatedAt: now.Add(-time.Duration(i%10) * 24 * time.Hour),
			Studio: &protocol.StudioMission{
				ProjectID: fmt.Sprintf("proj-%02d", i%8),
				Room:      roomID,
				Phase:     phase,
				Lead:      bot.Name,
				Provider:  "claude",
				Model:     "claude-sonnet-4-6",
				Hires: []protocol.StudioHire{
					{EmployeeID: fmt.Sprintf("emp-%04d-1", i), Name: "Dev A", Role: "Engineer", SessionID: sessions[(i+1)%len(sessions)].ID, Group: "core"},
					{EmployeeID: fmt.Sprintf("emp-%04d-2", i), Name: "Dev B", Role: "QA", SessionID: sessions[(i+2)%len(sessions)].ID, Group: "qa"},
				},
				Tasks: []protocol.StudioTask{
					{Title: "Build feature", EmployeeID: fmt.Sprintf("emp-%04d-1", i), SessionID: sessions[(i+1)%len(sessions)].ID, Status: "running"},
					{Title: "Run tests", EmployeeID: fmt.Sprintf("emp-%04d-2", i), SessionID: sessions[(i+2)%len(sessions)].ID, Status: "integrated"},
				},
				Charges: []protocol.StudioCharge{
					{Provider: "claude", Model: "claude-sonnet-4-6", USD: 0.05, Tokens: 12000, ElapsedMS: 3400, At: now},
					{Provider: "codex", Model: "gpt-5.3", USD: 0.03, Tokens: 8000, ElapsedMS: 2100, At: now},
				},
			},
		}
	}
	return items, bots, sessions
}

func TestPass17CollapseSpacesAndEnrichFloorParity(t *testing.T) {
	cases := [][2]string{
		{"", ""},
		{"plain", "plain"},
		{"hello world", "hello world"},
		{"  hello   world  ", "hello world"},
		{"a\tb\nc", "a b c"},
		{"  \t\n  ", ""},
		{"single  double", "single double"},
		{"café  latte", "café latte"},
	}
	for _, tc := range cases {
		if got := collapseSpaces(tc[0]); got != tc[1] {
			t.Errorf("collapseSpaces(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}

	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, _, sessions := seedStudioItems(20, now)
	// Make items[0] have no running task for emp0, and append a later duplicate ID with a running session to verify last-wins parity.
	items[0].Studio.Tasks = nil
	sessions[10].Status = protocol.SessionStatusRunning
	dup := items[0]
	dup.Studio = &protocol.StudioMission{
		Room:  items[0].Studio.Room,
		Phase: "building",
		Tasks: []protocol.StudioTask{
			{Title: "Later override task", EmployeeID: items[0].Studio.Hires[0].EmployeeID, SessionID: sessions[10].ID, Status: "running"},
		},
	}
	items = append(items, dup)

	var floor [12]officefloor.Crew
	floor[0] = officefloor.Crew{
		Room:      items[0].Studio.Room,
		Job:       items[0].ID,
		Phase:     "building",
		Names:     [4]string{items[0].Studio.Lead, "Engineer", "", ""},
		Keys:      [4]string{items[0].SessionID, "", "", ""},
		Employees: [4]string{items[0].BotID, items[0].Studio.Hires[0].EmployeeID, "", ""},
	}
	enrichFloorStatuses(&floor, items, sessions, now)
	if floor[0].SeatStatuses[0] == "" {
		t.Fatal("expected seat 0 status to be populated")
	}
	if !floor[0].Working[1] || floor[0].SeatStatuses[1] == "" {
		t.Fatalf("expected seat 1 working from duplicate item's running session, got Working=%v Status=%q", floor[0].Working[1], floor[0].SeatStatuses[1])
	}
}

func BenchmarkEnrichFloorStatuses(b *testing.B) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, _, sessions := seedStudioItems(1000, now)
	var base [12]officefloor.Crew
	for i := range base {
		it := items[i]
		base[i] = officefloor.Crew{
			Room:      companydata.Rooms[i%len(companydata.Rooms)].ID,
			Job:       it.ID,
			Phase:     "building",
			Names:     [4]string{it.Studio.Lead, "Engineer", "QA", ""},
			Keys:      [4]string{it.SessionID, it.Studio.Hires[0].SessionID, it.Studio.Hires[1].SessionID, ""},
			Employees: [4]string{it.BotID, it.Studio.Hires[0].EmployeeID, it.Studio.Hires[1].EmployeeID, ""},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		floor := base
		enrichFloorStatuses(&floor, items, sessions, now)
		if floor[0].SeatStatuses[0] == "" {
			b.Fatal("empty seat status")
		}
	}
}

func BenchmarkWallRows500(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, _, _ := seedStudioItems(500, now)
	projName := func(id string) string { return id }
	roomName := func(id string, _ int) string { return id }
	for _, mode := range []int{1, 2, 3, 5} {
		b.Run(fmt.Sprintf("mode=%d", mode), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			var sink []wallRow
			for range b.N {
				sink = wallRows(cx, items, mode, projName, roomName)
			}
			if len(sink) == 0 {
				b.Fatal("empty wallRows")
			}
		})
	}
}

func BenchmarkOfficeRoster1000(b *testing.B) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(1000, now)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []officeEmployee
	for range b.N {
		sink = officeRoster(items, bots)
	}
	if len(sink) == 0 {
		b.Fatal("empty roster")
	}
}

func BenchmarkDrawWall(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(200, now)
	prof := protocol.StudioProfile{Floors: protocol.StudioFloors}
	ws := wallSnapshot(items, companydata.OfficeFloors{}, prof, summarizeOffice(items, bots, now), now)
	var plans floorPlans
	for i := range plans {
		plans[i] = [][4]float32{{0.1, 0.1, 0.4, 0.4}, {0.5, 0.2, 0.9, 0.8}}
	}
	roomName := func(id string, _ int) string { return id }
	size := core.Size{Width: 1400, Height: 840}
	m := towerMotion{seconds: 1.5}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var d core.Drawing
		hits := drawWall(cx, &d, size, &plans, ws, roomName, now, false, [30]int{}, -1, m)
		if len(hits) == 0 {
			b.Fatal("empty hits")
		}
	}
}

func TestPass18OfficeRosterAndWallRowsParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(40, now)
	// Add a replaced stopped item and a NativeSwarm closed item to exercise all branches.
	items = append(items,
		protocol.BotItem{
			ID: "item-stopped", BotID: "bot-00", Status: protocol.BotItemWaiting, CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
			Studio: &protocol.StudioMission{Phase: "stopped", Room: "engineering", Lead: "Lead0"},
		},
		protocol.BotItem{
			ID: "item-retry", BotID: "bot-00", Status: protocol.BotItemInProgress, CreatedAt: now.Add(-1 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute),
			Studio: &protocol.StudioMission{Phase: "building", Room: "engineering", Lead: "Lead0", Previous: "item-stopped"},
		},
		protocol.BotItem{
			ID: "item-swarm", BotID: "bot-01", Status: protocol.BotItemClosed, CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
			Studio: &protocol.StudioMission{
				Phase: "review", Room: "engineering", Lead: "Lead1", NativeSwarm: true,
				Hires: []protocol.StudioHire{{EmployeeID: "item-swarm-member-1", Name: "TempMember", SessionID: "se-temp"}},
			},
		},
	)
	roster := officeRoster(items, bots)
	for _, r := range roster {
		if r.key == "item-swarm-member-1" {
			t.Fatalf("closed NativeSwarm member should be excluded from roster: %+v", r)
		}
		if r.key == "bot-00" && r.item.ID != "item-retry" {
			t.Fatalf("bot-00 should pick item-retry over replaced item-stopped, got %s", r.item.ID)
		}
	}
	projName := func(id string) string { return id }
	roomName := func(id string, _ int) string { return id }
	for _, mode := range []int{1, 2, 3, 5} {
		rows := wallRows(cx, items, mode, projName, roomName)
		if len(rows) == 0 {
			t.Fatalf("wallRows mode=%d returned empty", mode)
		}
		if mode != 5 {
			seenUnblocked := false
			for i, r := range rows {
				if !r.blocked {
					seenUnblocked = true
				} else if seenUnblocked {
					t.Fatalf("mode=%d row %d blocked after unblocked", mode, i)
				}
			}
		}
	}
}

func BenchmarkStudioCrews_200Items(b *testing.B) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(200, now)
	for _, tc := range []struct {
		name    string
		project string
	}{
		{"all_projects", ""},
		{"single_project", "proj-03"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				crews := studioCrews(items, bots, tc.project, "Mira", roomTitle)
				if crews == nil {
					b.Fatal("nil crews")
				}
			}
		})
	}
}

func BenchmarkOfficeStaffFloorAndWorkloads_200Items_40Staff(b *testing.B) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(200, now)
	staff := make([]protocol.StudioEmployee, 40)
	for i := range staff {
		roomID := companydata.Rooms[i%len(companydata.Rooms)].ID
		staff[i] = protocol.StudioEmployee{
			ID:    fmt.Sprintf("emp-%04d-1", i),
			Name:  fmt.Sprintf("Staff %02d", i),
			Room:  roomID,
			Seat:  i % 4,
			Look:  i % 24,
			Level: 0,
		}
	}
	base := studioCrews(items, bots, "", "Mira", roomTitle)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		floor := officeStaffFloor(base, staff, items, items)
		assignWorkloads(floor, staff, items)
		if floor == nil {
			b.Fatal("nil floor")
		}
	}
}

func BenchmarkOfficeMilestones_200Items(b *testing.B) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	items, _, _ := seedStudioItems(200, now)
	for i := range items {
		if i%4 == 0 {
			items[i].WorkspaceID = "ws-0"
		} else {
			items[i].WorkspaceID = "ws-other"
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := officeMilestones(items, "ws-0")
		if len(got) == 0 {
			b.Fatal("empty milestones")
		}
	}
}
