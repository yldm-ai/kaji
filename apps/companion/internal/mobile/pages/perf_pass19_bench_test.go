//go:build !js

package pages

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedPhoneSessionsPage(b *testing.B, nEntries int) (*sessionsPage, *state.AppState) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(s)
	now := time.Now()
	sessions := make([]protocol.SessionSnapshot, nEntries)
	for i := range sessions {
		st := protocol.SessionStatusIdle
		if i%5 == 0 {
			st = protocol.SessionStatusRunning
		} else if i%7 == 0 {
			st = protocol.SessionStatusError
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%100),
			Title:       fmt.Sprintf("Session %d", i),
			Provider:    "claude",
			Status:      st,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Second),
		}
	}
	s.Sessions.Set(sessions)
	p := &sessionsPage{
		cx:     cx,
		app:    s,
		filter: core.NewSignal(cx, state.SessionsAll),
		sort:   core.NewSignal(cx, 0),
		list:   state.NewSessionList(cx, s, func() bool { return false }),
	}
	_ = p.build()
	return p, s
}

func BenchmarkPhoneSessionsBuild_500Entries(b *testing.B) {
	p, _ := seedPhoneSessionsPage(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []sessionRow
	for range b.N {
		sink = p.build()
	}
	if len(sink) != 500 {
		b.Fatalf("got %d rows, want 500", len(sink))
	}
}

func BenchmarkPhoneSessionsBuildHeld_500Entries(b *testing.B) {
	p, _ := seedPhoneSessionsPage(b, 500)
	p.touched = true
	b.ReportAllocs()
	b.ResetTimer()
	var sink []sessionRow
	for range b.N {
		sink = p.build()
	}
	if len(sink) != 500 {
		b.Fatalf("got %d rows, want 500", len(sink))
	}
}

func TestPhoneSessionsBuildOrderAndHeld(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(s)
	now := time.Now()
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "done-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusIdle, UpdatedAt: now},
		{ID: "run-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning, UpdatedAt: now.Add(-time.Second)},
		{ID: "err-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusError, UpdatedAt: now.Add(-2 * time.Second)},
		{ID: "run-2", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning, UpdatedAt: now.Add(-3 * time.Second)},
	})
	p := &sessionsPage{
		cx:     cx,
		app:    s,
		filter: core.NewSignal(cx, state.SessionsAll),
		sort:   core.NewSignal(cx, 0),
		list:   state.NewSessionList(cx, s, func() bool { return false }),
	}
	got := p.build()
	wantIDs := []string{"run-1", "run-2", "done-1", "err-1"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len = %d, want %d", len(got), len(wantIDs))
	}
	for i, w := range wantIDs {
		if got[i].ID != w {
			t.Fatalf("row[%d] = %s, want %s", i, got[i].ID, w)
		}
	}
	// Hold list under touch: even if run-1 finishes and a new running session arrives, existing rows keep order and group.
	p.touched = true
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "done-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusIdle, UpdatedAt: now},
		{ID: "run-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusIdle, UpdatedAt: now.Add(time.Second)},
		{ID: "err-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusError, UpdatedAt: now.Add(-2 * time.Second)},
		{ID: "run-new", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning, UpdatedAt: now.Add(2 * time.Second)},
	})
	held := p.build()
	wantHeld := []string{"run-1", "run-2", "done-1", "err-1", "run-new"}
	if len(held) != len(wantHeld) {
		t.Fatalf("held len = %d, want %d", len(held), len(wantHeld))
	}
	for i, w := range wantHeld {
		if held[i].ID != w {
			t.Fatalf("held[%d] = %s, want %s", i, held[i].ID, w)
		}
	}
	if held[0].Group != state.SessionsRunning {
		t.Fatalf("held[0].Group = %v, want SessionsRunning", held[0].Group)
	}
}
