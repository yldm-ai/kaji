//go:build !js

package workspace

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkDesktopHeaderWithSchedules_SessionUpdate500 measures DesktopHeader reactive cost when schedules exist and an unrelated session updates among 500 sessions.
func BenchmarkDesktopHeaderWithSchedules_SessionUpdate500(b *testing.B) {
	now := time.Now()
	workspaces := make([]protocol.Workspace, 100)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i), Title: fmt.Sprintf("Workspace %03d", i), Cwd: "/repo"}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: workspaces[i%100].ID,
			Title:       fmt.Sprintf("Session %d", i),
			Provider:    "claude",
			Status:      protocol.SessionStatusIdle,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Second),
		}
	}
	sessions[0].Status = protocol.SessionStatusRunning
	at := now.Add(time.Hour)
	schedules := make([]protocol.Schedule, 20)
	for i := range schedules {
		schedules[i] = protocol.Schedule{
			ID:          fmt.Sprintf("sched-%02d", i),
			Name:        fmt.Sprintf("Schedule %d", i),
			WorkspaceID: workspaces[i%10].ID,
			NextRunAt:   &at,
		}
	}

	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.Schedules.Set(schedules)
		s.SelectedWorkspaceID.Set("ws-000")
		s.SelectedSessionID.Set("se-0000")
		return DesktopHeader(cx, s)
	}, nsgotest.Size(1100, 60), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[499].LastSequence = int64(10 + i)
		next[499].UpdatedAt = now.Add(time.Duration(i) * time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}
