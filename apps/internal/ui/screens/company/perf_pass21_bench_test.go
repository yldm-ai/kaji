//go:build !js

package company

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkBuildControlRoster_200Staff_300Items(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	staff := make([]protocol.StudioEmployee, 200)
	for i := range staff {
		staff[i] = protocol.StudioEmployee{
			ID:       fmt.Sprintf("emp-%03d", i),
			Name:     fmt.Sprintf("Employee %03d", i),
			Room:     Rooms[1+(i%10)].ID,
			Skill:    "engineering",
			Seat:     i % 4,
			Level:    i % protocol.StudioFloors,
			Provider: "claude",
		}
	}
	items := make([]protocol.BotItem, 300)
	for i := range items {
		st := protocol.BotItemInProgress
		phase := "building"
		if i%3 == 0 {
			st = protocol.BotItemClosed
			phase = "review"
		} else if i%5 == 0 {
			st = protocol.BotItemNeedsYou
			phase = "stopped"
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("mission-%03d", i),
			BotID:     fmt.Sprintf("emp-%03d", i%200),
			SessionID: fmt.Sprintf("se-%03d", i),
			Title:     fmt.Sprintf("Mission %03d", i),
			Status:    st,
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
			UpdatedAt: now.Add(-time.Duration((i*17)%300) * time.Second),
			Studio: &protocol.StudioMission{
				Phase:    phase,
				Lead:     fmt.Sprintf("Employee %03d", i%200),
				Room:     Rooms[1+(i%10)].ID,
				Level:    i % protocol.StudioFloors,
				ActiveID: fmt.Sprintf("se-%03d", i),
				Hires: []protocol.StudioHire{
					{EmployeeID: fmt.Sprintf("emp-%03d", (i+1)%200), Name: "Hire A", Role: "eng", SessionID: fmt.Sprintf("se-%03d", (i+1)%300)},
					{EmployeeID: fmt.Sprintf("emp-%03d", (i+2)%200), Name: "Hire B", Role: "qa", SessionID: fmt.Sprintf("se-%03d", (i+2)%300)},
				},
			},
		}
	}
	items[11].Studio.Previous = items[10].ID
	bots := make([]protocol.Bot, 40)
	for i := range bots {
		bots[i] = protocol.Bot{
			ID:            fmt.Sprintf("bot-%02d", i),
			Name:          fmt.Sprintf("Bot %02d", i),
			HomeSessionID: fmt.Sprintf("se-%03d", i),
		}
	}
	sessions := make([]protocol.SessionSnapshot, 350)
	for i := range sessions {
		st := protocol.SessionStatusIdle
		if i%4 == 0 {
			st = protocol.SessionStatusRunning
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:        fmt.Sprintf("se-%03d", i),
			Title:     fmt.Sprintf("Session %03d", i),
			Provider:  "claude",
			Model:     "claude-sonnet",
			Status:    st,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []ControlEmployee
	for range b.N {
		sink = BuildControlRoster(staff, items, bots, sessions, OfficeFloors{}, protocol.StudioFloors, now)
	}
	if len(sink) == 0 {
		b.Fatal("expected roster")
	}
}
