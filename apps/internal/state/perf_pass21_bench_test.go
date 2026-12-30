//go:build !js

package state

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkLiveSessionsOfAndSort_200WS_500Sessions_60Active(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:     fmt.Sprintf("ws-%03d", i),
			Title:  fmt.Sprintf("Workspace %03d", i),
			Branch: fmt.Sprintf("feat/branch-%03d", i),
			Cwd:    fmt.Sprintf("/repos/app/ws-%03d", i),
		}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		status := protocol.SessionStatusIdle
		var turnStart *time.Time
		var perms []protocol.SessionPermissionRequest
		if i < 60 {
			ts := now.Add(-time.Duration(i+1) * time.Minute)
			turnStart = &ts
			if i%5 == 0 {
				perms = []protocol.SessionPermissionRequest{{ID: fmt.Sprintf("perm-%d", i), CreatedAt: ts}}
			} else {
				status = protocol.SessionStatusRunning
			}
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:                 fmt.Sprintf("se-%03d", i),
			WorkspaceID:        fmt.Sprintf("ws-%03d", (i*3)%200),
			Title:              fmt.Sprintf("Session %03d", i),
			Provider:           "claude",
			Status:             status,
			TurnStartedAt:      turnStart,
			PendingPermissions: perms,
			UpdatedAt:          now.Add(-time.Duration(i) * time.Second),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := liveSessionsOf("srv-1", workspaces, sessions, now)
		sortLive(got)
		if len(got) == 0 {
			b.Fatal("expected live sessions")
		}
	}
}

func seedHomeProjectsBench(b *testing.B, nProjects, nWorkspaces int) (*core.Scope, *AppState) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.ActiveHostID.Set("host-1")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	projects := make([]protocol.Project, nProjects)
	for i := range nProjects {
		owner := fmt.Sprintf("org-%02d", i%12)
		projects[i] = protocol.Project{
			ID:            fmt.Sprintf("proj-%03d", i),
			Name:          fmt.Sprintf("service-%03d", i),
			Path:          fmt.Sprintf("/Users/dev/src/%s/service-%03d", owner, i),
			DefaultBranch: "main",
			RemoteURL:     fmt.Sprintf("https://github.com/%s/service-%03d.git", owner, i),
			IsGitRepo:     true,
		}
	}
	workspaces := make([]protocol.Workspace, nWorkspaces)
	for i := range nWorkspaces {
		p := &projects[i%nProjects]
		kind := protocol.WorkspaceKindWorktree
		if i < nProjects {
			kind = protocol.WorkspaceKindLocalCheckout
		}
		workspaces[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%03d", i),
			ProjectID: p.ID,
			Title:     fmt.Sprintf("Task %03d", i),
			Cwd:       p.Path,
			Kind:      kind,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			CheckoutStatus: &protocol.CheckoutStatus{
				Cwd:    p.Path,
				Branch: "main",
				Dirty:  i%4 == 0,
			},
		}
	}
	app.Projects.Set(projects)
	app.Workspaces.Set(workspaces)
	app.Home.ToggleProjectPin(projects[5])
	app.Home.ToggleProjectPin(projects[42])
	app.Home.ToggleOwnerGroups()
	return cx, app
}

func BenchmarkHomeProjectChoices_150Projects_300WS(b *testing.B) {
	_, app := seedHomeProjectsBench(b, 150, 300)
	b.Run("all", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := app.Home.ProjectChoices("")
			if len(got) != 150 {
				b.Fatalf("len=%d", len(got))
			}
		}
	})
	b.Run("query", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := app.Home.ProjectChoices("org-03 service")
			if len(got) == 0 {
				b.Fatal("expected matches")
			}
		}
	})
	b.Run("groups", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := app.Home.ProjectGroups("")
			if len(got) == 0 {
				b.Fatal("expected groups")
			}
		}
	})
}

func seedDiffOrderFiles(n int) ([]protocol.CheckoutDiffFile, []string) {
	files := make([]protocol.CheckoutDiffFile, n)
	order := make([]string, 0, n/2)
	for i := range n {
		dir := fmt.Sprintf("apps/internal/pkg%02d/sub%02d", i%15, (i/15)%5)
		gen := i%10 == 0
		p := fmt.Sprintf("%s/file_%03d.go", dir, i)
		if gen {
			p = fmt.Sprintf("%s/gen_%03d.pb.go", dir, i)
		}
		files[i] = protocol.CheckoutDiffFile{
			Path:      p,
			Status:    "modified",
			Additions: (i*7 + 3) % 200,
			Deletions: (i*5 + 1) % 100,
			Generated: gen,
		}
		if i%2 == 0 {
			order = append(order, p)
		}
	}
	return files, order
}

func BenchmarkDiffRankFiles_300Files(b *testing.B) {
	files, _ := seedDiffOrderFiles(300)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := DiffRankFiles(files)
		if len(got) != 300 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkDiffOrderedPathsAndPending_300Files(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
	app.SelectedWorkspaceID.Set("ws-1")
	files, order := seedDiffOrderFiles(300)
	app.DiffFiles.Set(files)
	scope := app.DiffReview.RankScope()
	hash := DiffOrderHash(files)
	app.DiffReview.StoreRanking(scope, hash, order, false)

	b.Run("OrderedPaths", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := OrderedPaths(files, order)
			if len(got) != 300 {
				b.Fatalf("len=%d", len(got))
			}
		}
	})
	b.Run("PendingOrder", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := app.DiffReview.PendingOrder(files)
			if len(got) != len(order) {
				b.Fatalf("len=%d", len(got))
			}
		}
	})
}

func BenchmarkReviewNotesThreadsAndUnresolved_80Items(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
	app.SelectedWorkspaceID.Set("ws-1")
	app.CheckoutStatus.Set(&protocol.CheckoutStatus{
		Cwd:         "/repo",
		PullRequest: &protocol.PullRequestInfo{Number: 42, State: "open"},
	})
	items := make([]protocol.PRTimelineItem, 0, 100)
	for i := range 20 {
		items = append(items, protocol.PRTimelineItem{
			ID:        fmt.Sprintf("rev-%02d", i),
			Kind:      "review",
			Author:    fmt.Sprintf("reviewer-%d", i%5),
			Body:      fmt.Sprintf("Review summary %d", i),
			CreatedAt: now.Add(time.Duration(i) * time.Minute),
		})
	}
	for i := range 80 {
		items = append(items, protocol.PRTimelineItem{
			ID:         fmt.Sprintf("rc-%03d", i),
			Kind:       "review_comment",
			ThreadID:   fmt.Sprintf("th-%02d", i%25),
			ReviewID:   fmt.Sprintf("rev-%02d", i%20),
			Author:     fmt.Sprintf("reviewer-%d", i%5),
			Path:       fmt.Sprintf("apps/internal/file_%02d.go", i%10),
			Line:       10 + i,
			Body:       fmt.Sprintf("Please check line %d", 10+i),
			IsResolved: i%3 == 0,
			CreatedAt:  now.Add(time.Duration(20+i) * time.Minute),
		})
	}
	app.ReviewNotes.pr.Set(prTimelineLoad{
		checkout: app.CheckoutID(),
		number:   42,
		timeline: &protocol.PRTimeline{Items: items},
	})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		th := app.ReviewNotes.Threads()
		unres := app.ReviewNotes.UnresolvedThreads()
		if len(th) == 0 || unres == 0 {
			b.Fatalf("th=%d unres=%d", len(th), unres)
		}
	}
}

func BenchmarkWaitingTerminals_20Terms_300WS(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	workspaces := make([]protocol.Workspace, 300)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i), Title: fmt.Sprintf("WS %03d", i)}
	}
	terms := make([]protocol.TerminalInfo, 20)
	for i := range terms {
		terms[i] = protocol.TerminalInfo{
			ID:          fmt.Sprintf("term-%02d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", 250+i),
			Title:       fmt.Sprintf("Shell %d", i),
			Active:      true,
			Activity:    &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput, ChangedAt: int64(1000 + i)},
		}
	}
	app.Workspaces.Set(workspaces)
	app.waitingTerminals.Set(terms)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.Home.WaitingTerminals()
		if len(got) != 20 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkProjectTeamTasks_200WS_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:          fmt.Sprintf("ws-%03d", i),
			ProjectID:   fmt.Sprintf("proj-%d", i%3),
			Title:       fmt.Sprintf("Task %03d", i),
			BoardStatus: protocol.BoardInReview,
		}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		labels := map[string]string{"kaji.project_team": "team-1", "kaji.bot_handle": "dev"}
		if i%5 == 0 {
			labels["kaji.bot_role"] = "worker"
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%03d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%200),
			Title:       fmt.Sprintf("Work %03d", i),
			Status:      protocol.SessionStatusIdle,
			Labels:      labels,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Minute),
		}
	}
	app.Workspaces.Set(workspaces)
	app.Sessions.Set(sessions)
	projID := "proj-0"
	team := protocol.BotGroup{ID: "team-1", ProjectID: &projID}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.ProjectTeamTasks(team)
		if len(got) == 0 {
			b.Fatal("expected tasks")
		}
	}
}

func BenchmarkControlMissionsThreadsAndLookup_300(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	items := make([]protocol.BotItem, 300)
	staff := make([]protocol.StudioEmployee, 50)
	for i := range staff {
		staff[i] = protocol.StudioEmployee{ID: fmt.Sprintf("emp-%03d", i), Name: fmt.Sprintf("Staff %d", i)}
	}
	for i := range items {
		st := protocol.BotItemInProgress
		if i%3 == 0 {
			st = protocol.BotItemClosed
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("item-%03d", i),
			BotID:     fmt.Sprintf("emp-%03d", i%50),
			SessionID: fmt.Sprintf("se-%03d", i),
			Title:     fmt.Sprintf("Mission %03d", i),
			Status:    st,
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
			UpdatedAt: now.Add(-time.Duration(i) * time.Second),
			Studio: &protocol.StudioMission{
				Phase: "building",
				Lead:  fmt.Sprintf("Staff %d", i%50),
				Hires: []protocol.StudioHire{
					{EmployeeID: fmt.Sprintf("emp-%03d", (i+1)%50), SessionID: fmt.Sprintf("hs-%03d-0", i)},
					{EmployeeID: fmt.Sprintf("emp-%03d", (i+2)%50), SessionID: fmt.Sprintf("hs-%03d-1", i)},
				},
				Tasks: []protocol.StudioTask{
					{EmployeeID: fmt.Sprintf("emp-%03d", (i+1)%50), SessionID: fmt.Sprintf("ts-%03d-0", i)},
				},
			},
		}
	}
	rows := make([]ControlRow, 300)
	for i := range rows {
		kind := AttentionWorking
		status := protocol.TaskRunning
		if i%3 == 0 {
			kind = AttentionPermission
			status = protocol.TaskNeedsInput
		}
		rows[i] = ControlRow{
			Key:    fmt.Sprintf("row-%03d", i),
			Kind:   kind,
			Status: status,
			At:     now.Add(-time.Duration((i*37)%300) * time.Minute),
			Workspace: protocol.Workspace{
				ID:     fmt.Sprintf("ws-%03d", i),
				Pinned: i%7 == 0,
			},
		}
	}
	b.Run("controlMissions", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := controlMissions(items)
			if len(got) != 300 {
				b.Fatalf("len=%d", len(got))
			}
		}
	})
	b.Run("ControlThreads_Waiting", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			got := ControlThreads(rows, ControlActive, nil)
			if len(got) != 300 {
				b.Fatalf("len=%d", len(got))
			}
		}
	})
	b.Run("MissionOfSession", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_, _, ok := MissionOfSession(items, "hs-250-1", staff)
			if !ok {
				b.Fatal("expected match")
			}
		}
	})
}

func BenchmarkPlaceBots_100(b *testing.B) {
	bots := make([]protocol.Bot, 100)
	ids := make([]string, 100)
	for i := range bots {
		bots[i] = protocol.Bot{ID: fmt.Sprintf("bot-%03d", i)}
		ids[i] = fmt.Sprintf("bot-%03d", 99-i)
	}
	work := make([]protocol.Bot, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		copy(work, bots)
		placeBots(work, ids)
	}
}
