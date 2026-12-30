//go:build !js

package pages

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedWorkTeamBench(b *testing.B, nStaff int) (*core.Scope, workTeam, []companydata.ControlEmployee) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.SinglePane.Set(true)
	navigation.Mount(app)

	now := time.Now()
	staff := make([]protocol.StudioEmployee, nStaff)
	workspaces := make([]protocol.Workspace, nStaff)
	sessions := make([]protocol.SessionSnapshot, nStaff)
	missions := make([]protocol.BotItem, nStaff)
	for i := range nStaff {
		empID := fmt.Sprintf("emp-%03d", i)
		wsID := fmt.Sprintf("ws-%03d", i)
		seID := fmt.Sprintf("se-%03d", i)
		room := "engineering"
		if i%5 == 0 {
			room = "lounge"
		}
		staff[i] = protocol.StudioEmployee{
			ID:        empID,
			Name:      fmt.Sprintf("Engineer %03d", i),
			Room:      room,
			Skill:     "systems",
			Seat:      i % 4,
			Level:     i / 20,
			Provider:  "claude",
			Model:     "claude-sonnet",
			HiredAt:   now,
			UpdatedAt: now,
		}
		workspaces[i] = protocol.Workspace{ID: wsID, Title: fmt.Sprintf("Work %03d", i), UpdatedAt: now}
		st := protocol.SessionStatusIdle
		if i%4 == 0 {
			st = protocol.SessionStatusRunning
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:          seID,
			WorkspaceID: wsID,
			Title:       fmt.Sprintf("Implement module %03d", i),
			Status:      st,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Second),
		}
		missions[i] = protocol.BotItem{
			ID:          fmt.Sprintf("m-%03d", i),
			BotID:       empID,
			Title:       fmt.Sprintf("Order %03d", i),
			Status:      protocol.BotItemInProgress,
			WorkspaceID: wsID,
			SessionID:   seID,
			Studio:      &protocol.StudioMission{},
			UpdatedAt:   now,
		}
	}
	app.Workspaces.Set(workspaces)
	app.Sessions.Set(sessions)
	app.Bots.StudioItems.Set(missions)

	itemsSig := core.NewSignalFunc(cx, missions, nil)
	game := app.Shell.StudioFor(cx)
	game.Ready.Set(true)
	game.Staff.Set(staff)
	game.StaffRead.Set(true)
	house := core.NewPersisted(cx, "bench.team.house", companydata.OfficeFloors{}, core.PersistOptions{})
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
	cp := orderui.NewControlPhone(cx, deps, project)
	team := workTeam{app: app, desk: cp}
	emps := cp.Now()
	if len(app.Control.Rows.Get()) == 0 {
		b.Fatal("expected control rows")
	}
	return cx, team, emps
}

func BenchmarkWorkTeamRoomsAndLines_100Staff(b *testing.B) {
	cx, team, emps := seedWorkTeamBench(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rooms := team.rooms(cx, "engineer")
		if len(rooms) == 0 {
			b.Fatal("expected rooms")
		}
		active := 0
		for _, e := range emps {
			if l := team.line(cx, e); l.Text != "" {
				active++
			}
		}
		if active == 0 {
			b.Fatal("expected lines")
		}
	}
}
