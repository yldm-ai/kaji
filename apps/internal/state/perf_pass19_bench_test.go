//go:build !js

package state

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedPetHosts(nWorkspaces, nSessions int) ([]RemoteHost, time.Time) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	workspaces := make([]protocol.Workspace, nWorkspaces)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%04d", i),
			Title:     fmt.Sprintf("Workspace %04d", i),
			Branch:    fmt.Sprintf("feat/ws-%04d", i),
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}
	sessions := make([]protocol.SessionSnapshot, nSessions)
	for i := range sessions {
		wsID := workspaces[i%nWorkspaces].ID
		s := protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: wsID,
			Title:       fmt.Sprintf("Session %04d", i),
			Status:      protocol.SessionStatusIdle,
			UpdatedAt:   now.Add(-time.Duration(i+10) * time.Minute),
		}
		switch {
		case i%50 == 0:
			s.Status = protocol.SessionStatusRunning
			s.UpdatedAt = now.Add(-time.Duration(i) * time.Second)
		case i%75 == 1:
			at := now.Add(-30 * time.Second)
			s.AttentionRequired = true
			s.AttentionReason = protocol.AttentionFinished
			s.AttentionTimestamp = &at
			s.UpdatedAt = at
		case i%100 == 2:
			at := now.Add(-10 * time.Minute)
			s.AttentionRequired = true
			s.AttentionReason = protocol.AttentionError
			s.AttentionTimestamp = &at
			s.UpdatedAt = at
		}
		if i%20 == 5 && i >= 5 {
			s.ParentSessionID = sessions[i-5].ID
			s.WorkspaceID = sessions[i-5].WorkspaceID
		}
		sessions[i] = s
	}
	return []RemoteHost{{Workspaces: workspaces, Sessions: sessions}}, now
}

func BenchmarkPetStatus_200WS_500Sessions(b *testing.B) {
	hosts, now := seedPetHosts(200, 500)
	b.ReportAllocs()
	b.ResetTimer()
	var sink PetStatus
	for range b.N {
		sink = petStatus(hosts, now)
	}
	if sink.Mood == PetIdle {
		b.Fatal("expected non-idle pet status")
	}
}

func BenchmarkPetSessions_200WS_500Sessions(b *testing.B) {
	hosts, now := seedPetHosts(200, 500)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []PetSession
	for range b.N {
		sink = petSessions(hosts, now)
	}
	if len(sink) == 0 {
		b.Fatal("expected busy pet sessions")
	}
}

func BenchmarkHostWorkspaceAttention_5Hosts_200WS_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	remotes := make(map[string]RemoteHost, 5)
	allHW := make([]HostWorkspace, 0, 200)
	for h := range 5 {
		hid := fmt.Sprintf("host-%02d", h)
		hname := fmt.Sprintf("Host %02d", h)
		ws := make([]protocol.Workspace, 40)
		sess := make([]protocol.SessionSnapshot, 100)
		for i := range ws {
			ws[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%d-%03d", h, i), Title: fmt.Sprintf("WS %d", i), UpdatedAt: now}
			allHW = append(allHW, HostWorkspace{HostID: hid, HostName: hname, Workspace: ws[i]})
		}
		for i := range sess {
			st := protocol.SessionStatusIdle
			if i%7 == 0 {
				st = protocol.SessionStatusRunning
			}
			sess[i] = protocol.SessionSnapshot{
				ID:          fmt.Sprintf("se-%d-%03d", h, i),
				WorkspaceID: ws[i%len(ws)].ID,
				Status:      st,
				UpdatedAt:   now,
			}
		}
		remotes[hid] = RemoteHost{ID: hid, Name: hname, Status: RemoteOnline, Workspaces: ws, Sessions: sess}
	}
	s.RemoteSessions.Set(remotes)
	s.RemoteWorkspaces.Set(allHW)

	b.ReportAllocs()
	b.ResetTimer()
	var sink AttentionKind
	for range b.N {
		for i := range allHW {
			k, _ := s.HostWorkspaceAttention(allHW[i])
			sink = k
		}
	}
	_ = sink
}

func BenchmarkFleetHostFolded_10Hosts_200WS(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	remotes := make(map[string]RemoteHost, 10)
	allHW := make([]HostWorkspace, 0, 200)
	for h := range 10 {
		hid := fmt.Sprintf("host-%02d", h)
		hname := fmt.Sprintf("Host %02d", h)
		ws := make([]protocol.Workspace, 20)
		sess := make([]protocol.SessionSnapshot, 50)
		for i := range ws {
			ws[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%d-%03d", h, i), Title: fmt.Sprintf("WS %d", i), UpdatedAt: now}
			allHW = append(allHW, HostWorkspace{HostID: hid, HostName: hname, Workspace: ws[i]})
		}
		for i := range sess {
			sess[i] = protocol.SessionSnapshot{
				ID:          fmt.Sprintf("se-%d-%03d", h, i),
				WorkspaceID: ws[i%len(ws)].ID,
				Status:      protocol.SessionStatusIdle,
				UpdatedAt:   now,
			}
		}
		remotes[hid] = RemoteHost{ID: hid, Name: hname, Status: RemoteOnline, Workspaces: ws, Sessions: sess}
	}
	s.RemoteSessions.Set(remotes)
	s.RemoteWorkspaces.Set(allHW)
	groups := s.FleetHosts("")

	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		for _, g := range groups {
			sink = s.Shell.FleetHostFolded(g)
		}
	}
	_ = sink
}

func BenchmarkProjectsElsewhere_5Hosts_100Projects(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	here := make([]protocol.Project, 25)
	for i := range here {
		here[i] = protocol.Project{
			ID:        fmt.Sprintf("local-%02d", i),
			Name:      fmt.Sprintf("repo-%02d", i),
			Path:      fmt.Sprintf("/repo/repo-%02d", i),
			RemoteURL: fmt.Sprintf("git@github.com:org/repo-%02d.git", i),
		}
	}
	s.Projects.Set(here)
	remotes := make(map[string]RemoteHost, 5)
	for h := range 5 {
		hid := fmt.Sprintf("host-%02d", h)
		projs := make([]protocol.Project, 20)
		ws := make([]protocol.Workspace, 40)
		for i := range projs {
			repoNum := (h*12 + i) % 80
			scheme := "https://github.com/org/"
			if h%2 == 1 {
				scheme = "git@github.com:org/"
			}
			projs[i] = protocol.Project{
				ID:        fmt.Sprintf("p-%d-%02d", h, i),
				Name:      fmt.Sprintf("repo-%02d", repoNum),
				Path:      fmt.Sprintf("/src/repo-%02d", repoNum),
				RemoteURL: fmt.Sprintf("%srepo-%02d.git", scheme, repoNum),
			}
		}
		for i := range ws {
			ws[i] = protocol.Workspace{
				ID:        fmt.Sprintf("ws-%d-%02d", h, i),
				ProjectID: projs[i%len(projs)].ID,
				UpdatedAt: now.Add(-time.Duration(h*100+i) * time.Minute),
			}
		}
		remotes[hid] = RemoteHost{ID: hid, Name: fmt.Sprintf("Host %02d", h), Status: RemoteOnline, Projects: projs, Workspaces: ws}
	}
	s.RemoteSessions.Set(remotes)

	b.ReportAllocs()
	b.ResetTimer()
	var sink []HomeProject
	for range b.N {
		sink = s.Home.ProjectsElsewhere("")
	}
	if len(sink) == 0 {
		b.Fatal("expected remote projects")
	}
}

func BenchmarkTaskFamilyUnrelatedUpsert_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%100),
			Title:       fmt.Sprintf("Session %d", i),
			Provider:    "claude",
			Status:      protocol.SessionStatusIdle,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Second),
		}
	}
	sessions[1].ParentSessionID = "se-0000"
	sessions[2].ParentSessionID = "se-0000"
	s.ActiveNav.Set(NavWorkspace)
	s.SidebarOpen.Set(true)
	s.Sessions.Set(sessions)
	s.SelectedWorkspaceID.Set("ws-000")
	s.SelectedSessionID.Set("se-0000")
	_ = s.Shell.TaskFamily.Get()

	b.ReportAllocs()
	b.ResetTimer()
	var sink TaskFamily
	for i := range b.N {
		upd := sessions[499]
		upd.LastSequence = int64(10 + i)
		upd.UpdatedAt = now.Add(time.Duration(i) * time.Second)
		s.upsertSession(upd)
		sink = s.Shell.TaskFamily.Get()
	}
	if !sink.HasSubtasks() {
		b.Fatal("expected subtasks")
	}
}

func BenchmarkWorkspaceSchedules_20Schedules_500Sessions(b *testing.B) {
	now := time.Now()
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	schedules := make([]protocol.Schedule, 20)
	for i := range schedules {
		schedules[i] = protocol.Schedule{
			ID:          fmt.Sprintf("sched-%02d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%10),
			NextRunAt:   at(time.Duration(20-i) * time.Minute),
		}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%100),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []protocol.Schedule
	for range b.N {
		sink = WorkspaceSchedules(schedules, sessions, "ws-000")
	}
	if len(sink) != 2 {
		b.Fatalf("got %d schedules, want 2", len(sink))
	}
}

func BenchmarkCleanupRowsAndFacets_300Candidates(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	cands := make([]protocol.WorkspaceCleanupCandidate, 300)
	space := make(map[string]protocol.WorkspaceSpaceUsage, 300)
	for i := range cands {
		wsID := fmt.Sprintf("ws-%04d", i)
		cands[i] = protocol.WorkspaceCleanupCandidate{
			WorkspaceID:    wsID,
			Title:          fmt.Sprintf("Feature Branch %04d Workspace", (i*73)%300),
			LastActivityAt: now.Add(-time.Duration(i%14) * 24 * time.Hour),
			Git: protocol.WorkspaceCleanupGit{Dirty: i%3 == 0, PRState: func() string {
				if i%5 == 0 {
					return "merged"
				}
				return "open"
			}()},
		}
		space[wsID] = protocol.WorkspaceSpaceUsage{
			WorkspaceID: wsID,
			TotalBytes:  int64((i%4)+1) * 512 * 1024 * 1024,
		}
	}
	s.Cleanup.Preview.Set(&protocol.WorkspaceCleanupPreview{Candidates: cands})
	s.Cleanup.Space.Set(space)
	s.Cleanup.Facets.Set([]string{CleanupFacetDirty, CleanupFacetLarge})

	sorts := []string{CleanupSortSize, CleanupSortName}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := range b.N {
		s.Cleanup.Sort.Set(sorts[i%len(sorts)])
		rows := s.Cleanup.Rows()
		sink = len(rows) + s.Cleanup.FacetCount(CleanupFacetMerged) + s.Cleanup.FacetCount(CleanupFacetLarge)
	}
	if sink == 0 {
		b.Fatal("expected cleanup rows")
	}
}

func BenchmarkBotsGroupActive_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		st := protocol.SessionStatusIdle
		var labels map[string]string
		if i%40 == 0 {
			st = protocol.SessionStatusRunning
			labels = map[string]string{
				"kaji.bot_role":     "group",
				"kaji.bot_group_id": "grp-1",
				"kaji.bot_id":       fmt.Sprintf("bot-%02d", i/40),
			}
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:     fmt.Sprintf("se-%04d", i),
			Status: st,
			Labels: labels,
		}
	}
	s.Sessions.Set(sessions)
	botIDs := []string{"bot-00", "bot-03", "bot-07", "bot-99"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		for _, id := range botIDs {
			sink = s.Bots.IsGroupBotActive("grp-1", id)
		}
		sink = sink || s.Bots.GroupCanStop("grp-1")
	}
	if !sink {
		b.Fatal("expected active bot")
	}
}

func TestPass19Parity(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	t.Run("PetTieBreakingAndChildren", func(t *testing.T) {
		at := now.Add(-30 * time.Second)
		// Two workspaces with equal fresh timestamps: earlier workspace in slice must win even if its session appears later in Sessions.
		hosts := []RemoteHost{{
			Workspaces: []protocol.Workspace{{ID: "ws-early", Title: "Early"}, {ID: "ws-late", Title: "Late"}},
			Sessions: []protocol.SessionSnapshot{
				{ID: "se-late", WorkspaceID: "ws-late", Title: "Late", AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: &at, UpdatedAt: at},
				{ID: "se-early", WorkspaceID: "ws-early", Title: "Early", AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: &at, UpdatedAt: at},
			},
		}}
		fresh, _, ok := freshUnread(hosts, now)
		if !ok || fresh.WorkspaceID != "ws-early" || fresh.SessionID != "se-early" {
			t.Fatalf("freshUnread = %+v, ok=%v; want ws-early/se-early", fresh, ok)
		}
	})

	t.Run("FleetHostCountAndAttention", func(t *testing.T) {
		cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
		defer cx.Dispose()
		s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		wsA := []protocol.Workspace{{ID: "wa", Title: "A"}}
		wsB := []protocol.Workspace{{ID: "wb", Title: "B"}}
		s.RemoteSessions.Set(map[string]RemoteHost{
			"h1": {ID: "h1", Name: "Alpha", ServerID: "srv-1", Status: RemoteOnline, Workspaces: wsA, Sessions: []protocol.SessionSnapshot{{ID: "s1", WorkspaceID: "wa", Status: protocol.SessionStatusRunning}}},
			"h2": {ID: "h2", Name: "Beta", ServerID: "srv-2", Status: RemoteOffline, Workspaces: wsB, Sessions: []protocol.SessionSnapshot{{ID: "s2", WorkspaceID: "wb", AttentionRequired: true, AttentionReason: protocol.AttentionError}}},
			"h3": {ID: "h3", Name: "Hub", ServerID: "srv-2", Hub: true, Status: RemoteOnline, Workspaces: wsB},
		})
		s.RemoteWorkspaces.Set([]HostWorkspace{
			{HostID: "h1", HostName: "Alpha", Workspace: wsA[0]},
			{HostID: "h2", HostName: "Beta", Workspace: wsB[0]},
		})
		if got, want := s.countFleetHosts(), len(s.FleetHosts("")); got != want {
			t.Fatalf("countFleetHosts() = %d, want len(FleetHosts) = %d", got, want)
		}
		if k, off := s.HostWorkspaceAttention(HostWorkspace{HostID: "h1", Workspace: wsA[0]}); k != AttentionWorking || off {
			t.Fatalf("h1 attention = (%v, %v), want (Working, false)", k, off)
		}
		if k, off := s.HostWorkspaceAttention(HostWorkspace{HostID: "h2", Workspace: wsB[0]}); k != AttentionFailed || !off {
			t.Fatalf("h2 attention = (%v, %v), want (Failed, true)", k, off)
		}
	})

	t.Run("ProjectsElsewhereDedup", func(t *testing.T) {
		cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
		defer cx.Dispose()
		s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{
			{ID: "p-local", Name: "Kaji", RemoteURL: "git@github.com:Yldm-AI/Kaji.git"},
		})
		s.RemoteSessions.Set(map[string]RemoteHost{
			"h1": {
				ID: "h1", Name: "Studio", Status: RemoteOnline,
				Projects: []protocol.Project{
					{ID: "r1", Name: "kaji", RemoteURL: "https://github.com/yldm-ai/kaji"},
					{ID: "r2", Name: "tool", RemoteURL: "ssh://git@git.example.com:2222/team/tool.git"},
					{ID: "r3", Name: "tool-other-port", RemoteURL: "ssh://git@git.example.com:2223/team/tool.git"},
				},
				Workspaces: []protocol.Workspace{
					{ID: "w1", ProjectID: "r2", UpdatedAt: now},
					{ID: "w2", ProjectID: "r3", UpdatedAt: now.Add(-time.Minute)},
				},
			},
			"h2": {
				ID: "h2", Name: "Box", Status: RemoteOnline,
				Projects: []protocol.Project{
					{ID: "r4", Name: "tool-dup", RemoteURL: "ssh://git@git.example.com:2222/team/tool"},
				},
				Workspaces: []protocol.Workspace{{ID: "w3", ProjectID: "r4", UpdatedAt: now.Add(-2 * time.Minute)}},
			},
		})
		got := s.Home.ProjectsElsewhere("")
		if len(got) != 2 || got[0].Project.Name != "tool" || got[1].Project.Name != "tool-other-port" {
			t.Fatalf("ProjectsElsewhere = %+v, want [tool, tool-other-port]", got)
		}
	})

	t.Run("TaskFamilyFastPathHandlesArchivedFlip", func(t *testing.T) {
		cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
		defer cx.Dispose()
		s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.ActiveNav.Set(NavWorkspace)
		s.SidebarOpen.Set(true)
		child := protocol.SessionSnapshot{ID: "child", WorkspaceID: "ws-1", ParentSessionID: "root", Archived: true, UpdatedAt: now}
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "root", WorkspaceID: "ws-1", UpdatedAt: now},
			child,
		})
		s.SelectedWorkspaceID.Set("ws-1")
		s.SelectedSessionID.Set("root")
		if f := s.Shell.TaskFamily.Get(); f.HasSubtasks() {
			t.Fatalf("archived child should not appear: %+v", f)
		}
		child.Archived = false
		s.upsertSession(child)
		if f := s.Shell.TaskFamily.Get(); !f.HasSubtasks() {
			t.Fatalf("unarchived child must appear in TaskFamily: %+v", f)
		}
	})
}
