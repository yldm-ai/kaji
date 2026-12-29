//go:build !js

package orders

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkControlPhoneRosterUpdate100 measures ControlPhone.Now & ByID reactive memo overhead across 100 employees when sessions refresh.
func BenchmarkControlPhoneRosterUpdate100(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(app)

	now := time.Now()
	staff := make([]protocol.StudioEmployee, 100)
	sessions := make([]protocol.SessionSnapshot, 100)
	for i := range 100 {
		staff[i] = protocol.StudioEmployee{
			ID:        fmt.Sprintf("emp-%03d", i),
			Name:      fmt.Sprintf("Employee %03d", i),
			Room:      "engineering",
			Skill:     "backend",
			Seat:      i % 4,
			Level:     i / 20,
			Provider:  "claude",
			Model:     "claude-sonnet",
			HiredAt:   now,
			UpdatedAt: now,
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:        fmt.Sprintf("se-%03d", i),
			Title:     fmt.Sprintf("Task %03d", i),
			Provider:  "claude",
			Status:    protocol.SessionStatusIdle,
			UpdatedAt: now,
		}
	}
	app.Sessions.Set(sessions)
	itemsSig := core.NewSignalFunc(cx, []protocol.BotItem(nil), nil)
	game := &state.StudioState{
		Ready:     core.NewSignal(cx, true),
		Staff:     core.NewSignalFunc(cx, staff, nil),
		StaffRead: core.NewSignal(cx, true),
		Busy:      core.NewSignal(cx, false),
	}
	house := core.NewPersisted(cx, "bench.house", companydata.OfficeFloors{}, core.PersistOptions{})
	project := core.NewSignal(cx, "")
	deps := companydata.ControlRoomDeps{
		App:        app,
		Game:       game,
		Kind:       func() string { return "game" },
		Floors:     func() int { return 5 },
		FloorIndex: core.NewSignal(cx, 0),
		House:      house,
		Items:      itemsSig.Get,
		Find:       func(string) protocol.BotItem { return protocol.BotItem{} },
		Bots:       func() []protocol.Bot { return nil },
		RoomName:   func(room string, _ int) string { return room },
		ProjectID:  project.Get,
		SeatCount:  func() int { return 4 },
		SelectedID: core.NewSignal(cx, ""),
		FocusRoom:  core.NewSignal(cx, ""),
		FocusSeat:  core.NewSignal(cx, 0),
	}
	cp := NewControlPhone(cx, deps, project)
	_ = cp.Now()
	_ = cp.ByID()

	// Trigger Roster -> ControlPhone.Now -> ControlPhone.ByID recomputation with 99 unchanged + 1 changed tail employee.
	staffA := append([]protocol.StudioEmployee(nil), staff...)
	staffB := append([]protocol.StudioEmployee(nil), staff...)
	staffB[99].Name = "Employee 099B"
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i%2 == 0 {
			game.Staff.Set(staffB)
		} else {
			game.Staff.Set(staffA)
		}
		if len(cp.Now()) == 0 || len(cp.ByID()) == 0 {
			b.Fatal("empty roster")
		}
	}
}

func TestPass12ControlEmployeeEqualParity(t *testing.T) {
	fieldcheck.EveryField(t, equalStudioEmployeePtr)
	fieldcheck.EveryField(t, equalControlEmployee)

	now := time.Now().UTC().Truncate(time.Second)
	s1 := protocol.StudioEmployee{ID: "e1", Name: "Ada", Room: "eng", HiredAt: now, UpdatedAt: now}
	s2 := s1
	e1 := companydata.ControlEmployee{
		ID:          "e1",
		Name:        "Ada",
		Room:        "eng",
		StaffRecord: &s1,
		Permissions: []protocol.SessionPermissionRequest{{ID: "p1", ToolName: "shell", Command: "ls"}},
		Questions:   []protocol.SessionQuestionRequest{{ID: "q1", Title: "Confirm?"}},
	}
	e2 := e1
	e2.StaffRecord = &s2
	e2.Permissions = append([]protocol.SessionPermissionRequest(nil), e1.Permissions...)
	e2.Questions = append([]protocol.SessionQuestionRequest(nil), e1.Questions...)
	e3 := e2
	s3 := s2
	s3.Name = "Grace"
	e3.StaffRecord = &s3

	if got, want := equalControlEmployee(e1, e2), reflect.DeepEqual(e1, e2); got != want {
		t.Errorf("equalControlEmployee(same) = %v, want %v", got, want)
	}
	if got, want := equalControlEmployee(e1, e3), reflect.DeepEqual(e1, e3); got != want {
		t.Errorf("equalControlEmployee(diff) = %v, want %v", got, want)
	}
}

func BenchmarkGroupOrders100(b *testing.B) {
	now := time.Now().UTC()
	items := make([]protocol.BotItem, 100)
	for i := range items {
		phase := "working"
		status := protocol.BotItemInProgress
		switch i % 5 {
		case 0:
			status, phase = protocol.BotItemNeedsYou, "review"
		case 1:
			status, phase = protocol.BotItemClosed, "review"
		case 2:
			status, phase = protocol.BotItemWaiting, "stopped"
		case 3:
			status, phase = protocol.BotItemClosed, "cancelled"
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("item-%03d", i),
			Title:     fmt.Sprintf("Order %d", i),
			Status:    status,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			Studio:    &protocol.StudioMission{Phase: phase, Lead: "Mira"},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := groupOrders(items)
		if len(out[ordersNeedYou]) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkOrderAsks500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{ID: fmt.Sprintf("se-%03d", i)}
	}
	sessions[490].PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1"}}
	app.Sessions.Set(sessions)
	it := protocol.BotItem{ID: "item-1", Status: protocol.BotItemNeedsYou, Studio: &protocol.StudioMission{Phase: "working", ActiveID: "se-490"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !asks(app, it) {
			b.Fatal("expected true")
		}
	}
}
