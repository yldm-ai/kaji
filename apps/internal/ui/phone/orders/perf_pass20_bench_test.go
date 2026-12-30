//go:build !js

package orders

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedWorkComposeBench(b *testing.B, nStaff int) (*core.Scope, *WorkCompose) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(app)

	now := time.Now()
	staff := make([]protocol.StudioEmployee, nStaff)
	sessions := make([]protocol.SessionSnapshot, nStaff)
	for i := range nStaff {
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
		st := protocol.SessionStatusIdle
		if i%3 == 0 {
			st = protocol.SessionStatusRunning
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:                fmt.Sprintf("se-%03d", i),
			Title:             fmt.Sprintf("Task %03d", i),
			Provider:          "claude",
			Status:            st,
			AttentionRequired: i%5 == 0,
			UpdatedAt:         now,
		}
	}
	app.Sessions.Set(sessions)
	app.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady},
	})
	itemsSig := core.NewSignalFunc(cx, []protocol.BotItem(nil), nil)
	game := &state.StudioState{
		Ready:     core.NewSignal(cx, true),
		Staff:     core.NewSignalFunc(cx, staff, nil),
		StaffRead: core.NewSignal(cx, true),
		Busy:      core.NewSignal(cx, false),
	}
	house := core.NewPersisted(cx, "bench.compose.house", companydata.OfficeFloors{}, core.PersistOptions{})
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
	recents := core.NewPersisted(cx, "bench.compose.recents", []string{
		"staff-emp-090", "staff-emp-042", "room-1-engineering", "staff-emp-007", "session-claude", "auto",
	}, core.PersistOptions{})
	w := &WorkCompose{
		App:     app,
		Desk:    cp,
		To:      core.NewSignal(cx, WorkTo{Key: "staff-emp-050", Staff: "emp-050"}),
		Recents: recents,
		Lined:   core.NewSignalFunc(cx, []string(nil), nil),
		All:     core.NewSignal(cx, ""),
	}
	return cx, w
}

func BenchmarkWorkComposeLine_100Staff(b *testing.B) {
	_, w := seedWorkComposeBench(b, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.Lined.Set(nil)
		w.Line()
		if len(w.Lined.GetUntracked()) < 100 {
			b.Fatal("expected lined entries")
		}
	}
}

func BenchmarkWorkComposeStrip_100Staff(b *testing.B) {
	cx, w := seedWorkComposeBench(b, 100)
	w.Line()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := w.strip(cx)
		if len(got) < 100 {
			b.Fatal("expected strip items")
		}
	}
}
