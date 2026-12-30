//go:build !js

package spaces

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkSidebarPhoneArchived1000 measures grouping and filtering 1,000 archived workspaces across 50 projects.
func BenchmarkSidebarPhoneArchived1000(b *testing.B) {
	now := time.Now()
	projects := make([]protocol.Project, 50)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("p-%02d", i), Name: fmt.Sprintf("Project %02d", i)}
	}
	workspaces := make([]protocol.Workspace, 1000)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%04d", i),
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Archived task %04d", i),
			Branch:    fmt.Sprintf("archive/branch-%04d", i),
			Comment:   "completed work",
			Archived:  true,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var secs []state.SidebarSection
		app.Post(func() {
			secs = phoneArchived(s)
		})
		app.Settle()
		if len(secs) != 50 {
			b.Fatalf("got %d sections, want 50", len(secs))
		}
	}
}

func TestSidebarIndexHelpers(t *testing.T) {
	now := time.Now()
	sessions := []protocol.SessionSnapshot{
		{ID: "child", WorkspaceID: "ws-1", ParentSessionID: "root", Title: "Child", UpdatedAt: now.Add(time.Minute)},
		{ID: "archived", WorkspaceID: "ws-1", Archived: true, Title: "Old", UpdatedAt: now.Add(2 * time.Minute)},
		{ID: "root-old", WorkspaceID: "ws-1", Title: "Root Old", UpdatedAt: now.Add(-time.Minute)},
		{ID: "root-new", WorkspaceID: "ws-1", Title: "Root New", UpdatedAt: now},
	}
	if id, title := sidebar.RowSessionFrom(sessions); id != "root-new" || title != "Root New" {
		t.Fatalf("rowSessionFrom = (%q, %q), want (root-new, Root New)", id, title)
	}
	if id, title := sidebar.RowSessionFrom(nil); id != "" || title != "" {
		t.Fatalf("rowSessionFrom(nil) = (%q, %q), want empty", id, title)
	}

	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "p1", Name: "Alpha"}, {ID: "p2", Name: "Beta"}})
		s.Workspaces.Set([]protocol.Workspace{
			{ID: "w1", ProjectID: "p1", Title: "Fix bug", Branch: "fix/a", Archived: true, UpdatedAt: now},
			{ID: "w2", ProjectID: "p2", Title: "Add feat", Branch: "feat/b", Comment: "ready", Archived: true, UpdatedAt: now.Add(-time.Minute)},
			{ID: "w3", ProjectID: "p1", Title: "Active", Archived: false, UpdatedAt: now},
		})
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	var secs []state.SidebarSection
	app.Post(func() { secs = phoneArchived(s) })
	app.Settle()
	if len(secs) != 2 || secs[0].Name != "Alpha" || secs[1].Name != "Beta" {
		t.Fatalf("phoneArchived() = %+v", secs)
	}
	app.Post(func() {
		s.SidebarFilter.Set("feat/b ready")
		secs = phoneArchived(s)
	})
	app.Settle()
	if len(secs) != 1 || len(secs[0].Workspaces) != 1 || secs[0].Workspaces[0].ID != "w2" {
		t.Fatalf("phoneArchived(cross-field query) = %+v", secs)
	}
}

func BenchmarkPhoneSpacesOverview_200WS_500Sessions_50Projects(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	clock := core.NewManualClock(now)
	projects := make([]protocol.Project, 50)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("p-%02d", i), Name: fmt.Sprintf("Project %02d", i)}
	}
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%03d", i),
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Task %03d", i),
			Branch:    fmt.Sprintf("feat/task-%03d", i),
			CreatedAt: now.Add(-time.Duration(i+1) * time.Minute),
			UpdatedAt: now.Add(-time.Duration(i+1) * time.Minute),
		}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		ws := workspaces[i%len(workspaces)]
		st := protocol.SessionStatusIdle
		var perms []protocol.SessionPermissionRequest
		attn := false
		reason := ""
		switch i % 7 {
		case 0:
			perms = []protocol.SessionPermissionRequest{{ID: fmt.Sprintf("perm-%d", i)}}
		case 1:
			st = protocol.SessionStatusRunning
		case 2:
			st = protocol.SessionStatusError
			attn = true
			reason = protocol.AttentionError
		case 3:
			attn = true
			reason = protocol.AttentionFinished
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:                 fmt.Sprintf("se-%03d", i),
			WorkspaceID:        ws.ID,
			ProjectID:          ws.ProjectID,
			Provider:           "claude",
			Title:              fmt.Sprintf("Session %03d", i),
			Status:             st,
			AttentionRequired:  attn,
			AttentionReason:    reason,
			PendingPermissions: perms,
			UpdatedAt:          now.Add(-time.Duration(i+1) * time.Second),
		}
	}
	remotes := make(map[string]state.RemoteHost, 4)
	for h := range 4 {
		hid := fmt.Sprintf("host-%d", h)
		rws := make([]protocol.Workspace, 12)
		rss := make([]protocol.SessionSnapshot, 30)
		for j := range rws {
			rws[j] = protocol.Workspace{
				ID:        fmt.Sprintf("rws-%d-%d", h, j),
				Title:     fmt.Sprintf("Remote task %d-%d", h, j),
				UpdatedAt: now.Add(-time.Duration(j+1) * time.Minute),
			}
		}
		for j := range rss {
			rss[j] = protocol.SessionSnapshot{
				ID:          fmt.Sprintf("rse-%d-%d", h, j),
				WorkspaceID: rws[j%len(rws)].ID,
				Provider:    "codex",
				Title:       fmt.Sprintf("Remote session %d-%d", h, j),
				Status:      protocol.SessionStatusRunning,
				UpdatedAt:   now.Add(-time.Duration(j+1) * time.Second),
			}
		}
		remotes[hid] = state.RemoteHost{
			ID:         hid,
			Name:       fmt.Sprintf("Host %d", h),
			ServerID:   fmt.Sprintf("srv-%d", h),
			Hub:        true,
			Status:     state.RemoteOnline,
			Workspaces: rws,
			Sessions:   rss,
		}
	}

	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		navigation.Mount(s)
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.RemoteSessions.Set(remotes)
		idx := sidebar.NewSidebarIndex(cx, s, func() []string { return nil }, func() string { return "" })
		sections := func() []state.SidebarSection { return s.Shell.SidebarSections() }
		hosts := func() []state.HostGroup { return s.FleetHosts("") }
		statusFilter := core.NewSignal(cx, spaceStatusAll)
		projectFilter := core.NewSignal(cx, "")
		no := func() bool { return false }
		return core.View{Children: []core.Node{
			phoneProjectsOverview(cx, s, idx, projectFilter, no, no),
			phoneRecentTasks(cx, s, idx, sections, hosts, projectFilter, statusFilter, no, no, func() {}),
		}}
	}, nsgotest.Size(390, 700), nsgotest.Idiom(core.IdiomPhone), nsgotest.Clock(clock), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		idx := i % len(next)
		next[idx].UpdatedAt = now.Add(time.Duration(i+1) * time.Second)
		if i%2 == 0 {
			next[idx].Status = protocol.SessionStatusRunning
		} else {
			next[idx].Status = protocol.SessionStatusIdle
		}
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}
