package state

import (
	"maps"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkStartsFastPathAndChildParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()

	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	t2 := t0.Add(5 * time.Minute)

	s.Workspaces.Set([]protocol.Workspace{
		{ID: "ws-1", Title: "WS 1", UpdatedAt: t0},
		{ID: "ws-2", Title: "WS 2", UpdatedAt: t0},
	})
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "se-parent", WorkspaceID: "ws-1", Status: protocol.SessionStatusIdle, CreatedAt: t0, TurnStartedAt: &t0},
		{ID: "se-child", WorkspaceID: "ws-1", ParentSessionID: "se-parent", Status: protocol.SessionStatusRunning, CreatedAt: t1, TurnStartedAt: &t1},
		{ID: "se-2", WorkspaceID: "ws-2", Status: protocol.SessionStatusRunning, CreatedAt: t0, TurnStartedAt: &t0},
	})

	var prevRef map[string]workStart
	checkMatchesReference := func(step string) {
		t.Helper()
		got := s.Home.workStarts.Get()
		prevRef = workStarts(prevRef, s.Sessions.GetUntracked(), s.RemoteHosts())
		if !maps.Equal(got, prevRef) {
			t.Fatalf("%s: workStarts=%v, want=%v", step, got, prevRef)
		}
	}

	checkMatchesReference("initial")
	if got := s.Home.workStarts.Get(); len(got) != 2 {
		t.Fatalf("expected 2 working workspaces (including child under ws-1), got %v", got)
	}

	// Upsert changing only LastSequence/UpdatedAt should hit the fast path and preserve exact starts.
	s.upsertSession(protocol.SessionSnapshot{
		ID: "se-2", WorkspaceID: "ws-2", Status: protocol.SessionStatusRunning,
		CreatedAt: t0, TurnStartedAt: &t0, LastSequence: 42, UpdatedAt: t2,
	})
	checkMatchesReference("sequence-only-upsert")

	// Upsert changing TurnStartedAt must invalidate workUnchanged and update ws-2 start.
	s.upsertSession(protocol.SessionSnapshot{
		ID: "se-2", WorkspaceID: "ws-2", Status: protocol.SessionStatusRunning,
		CreatedAt: t0, TurnStartedAt: &t2, LastSequence: 43, UpdatedAt: t2,
	})
	checkMatchesReference("turn-started-change")

	// Stopping se-child must remove ws-1 from workStarts.
	s.upsertSession(protocol.SessionSnapshot{
		ID: "se-child", WorkspaceID: "ws-1", ParentSessionID: "se-parent",
		Status: protocol.SessionStatusIdle, CreatedAt: t1, TurnStartedAt: &t1,
	})
	checkMatchesReference("child-stopped")
	if _, ok := s.Home.workStarts.Get()["ws-1"]; ok {
		t.Fatalf("expected ws-1 removed from workStarts after child stopped")
	}

	// Archiving se-2 must remove ws-2 from workStarts.
	s.upsertSession(protocol.SessionSnapshot{
		ID: "se-2", WorkspaceID: "ws-2", Status: protocol.SessionStatusRunning,
		Archived: true, CreatedAt: t0, TurnStartedAt: &t2,
	})
	checkMatchesReference("archived")
	if len(s.Home.workStarts.Get()) != 0 {
		t.Fatalf("expected empty workStarts after all stopped/archived, got %v", s.Home.workStarts.Get())
	}
}

func TestSidebarSectionsProjectParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()

	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	s.Projects.Set([]protocol.Project{
		{ID: "p1", Name: "Alpha", Path: "/repo/alpha"},
		{ID: "p2", Name: "Beta", Path: "/repo/beta"},
	})
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "ws-pin", ProjectID: "p2", Title: "Pinned WS", Pinned: true, UpdatedAt: t0},
		{ID: "ws-idle", ProjectID: "p1", Title: "Idle WS", UpdatedAt: t0.Add(3 * time.Minute)},
		{ID: "ws-run", ProjectID: "p1", Title: "Running WS", UpdatedAt: t0.Add(1 * time.Minute)},
		{ID: "ws-attn", ProjectID: "p2", Title: "Attention WS", UpdatedAt: t0},
		{ID: "ws-arch", ProjectID: "p1", Title: "Archived WS", Archived: true, UpdatedAt: t0.Add(5 * time.Minute)},
	})
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "s-run", WorkspaceID: "ws-run", Status: protocol.SessionStatusRunning},
		{ID: "s-attn", WorkspaceID: "ws-attn", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-1"}}},
	})
	s.SidebarActiveFirst.Set(true)
	_ = s.Shell.SidebarGrouping.Set(SidebarGroupProject)

	secs := s.Shell.sidebarSectionsProject()
	if len(secs) != 3 {
		t.Fatalf("got %d sections, want 3 (pinned + p2 + p1)", len(secs))
	}
	if secs[0].Kind != "pinned" || len(secs[0].Workspaces) != 1 || secs[0].Workspaces[0].ID != "ws-pin" {
		t.Fatalf("unexpected pinned section: %+v", secs[0])
	}
	// Active-first puts attention (ws-attn in p2) before running (ws-run in p1), then idle (ws-idle in p1).
	if secs[1].ProjectID != "p2" || secs[1].Name != "Beta" || len(secs[1].Workspaces) != 1 || secs[1].Workspaces[0].ID != "ws-attn" {
		t.Fatalf("unexpected section 1: %+v", secs[1])
	}
	if secs[2].ProjectID != "p1" || secs[2].Name != "Alpha" || len(secs[2].Workspaces) != 2 || secs[2].Workspaces[0].ID != "ws-run" || secs[2].Workspaces[1].ID != "ws-idle" {
		t.Fatalf("unexpected section 2: %+v", secs[2])
	}

	// Query filter should match across project name and workspace title.
	s.SidebarFilter.Set("alpha")
	filtered := s.Shell.sidebarSectionsProject()
	if len(filtered) != 1 || filtered[0].ProjectID != "p1" || len(filtered[0].Workspaces) != 2 {
		t.Fatalf("unexpected filtered sections for 'alpha': %+v", filtered)
	}
}
