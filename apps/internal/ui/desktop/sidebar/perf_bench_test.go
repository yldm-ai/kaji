//go:build !js

package sidebar

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedSidebarBenchData(nWorkspaces, sessionsPerWS int) ([]protocol.Project, []protocol.Workspace, []protocol.SessionSnapshot) {
	now := time.Now()
	projects := make([]protocol.Project, 20)
	for i := range projects {
		projects[i] = protocol.Project{
			ID:   fmt.Sprintf("proj-%02d", i),
			Name: fmt.Sprintf("Project %02d", i),
			Path: fmt.Sprintf("/repo/proj-%02d", i),
		}
	}
	workspaces := make([]protocol.Workspace, nWorkspaces)
	sessions := make([]protocol.SessionSnapshot, 0, nWorkspaces*sessionsPerWS)
	for i := range nWorkspaces {
		wsID := fmt.Sprintf("ws-%04d", i)
		projID := projects[i%len(projects)].ID
		parentID := ""
		if i > 0 && i%10 == 0 {
			parentID = fmt.Sprintf("ws-%04d", i-1)
		}
		workspaces[i] = protocol.Workspace{
			ID:                wsID,
			ProjectID:         projID,
			ParentWorkspaceID: parentID,
			Title:             fmt.Sprintf("Workspace %04d feature branch", i),
			Branch:            fmt.Sprintf("feat/task-%04d", i),
			UpdatedAt:         now.Add(-time.Duration(i) * time.Minute),
			CheckoutStatus: &protocol.CheckoutStatus{
				Additions: i % 50,
				Deletions: i % 20,
			},
		}
		for j := range sessionsPerWS {
			st := protocol.SessionStatusIdle
			var turnStart *time.Time
			if i%5 == 0 && j == 0 {
				st = protocol.SessionStatusRunning
				t0 := now.Add(-2 * time.Minute)
				turnStart = &t0
			}
			sessions = append(sessions, protocol.SessionSnapshot{
				ID:            fmt.Sprintf("se-%04d-%d", i, j),
				WorkspaceID:   wsID,
				Title:         fmt.Sprintf("Session %d", j),
				Provider:      "claude",
				Status:        st,
				TurnStartedAt: turnStart,
				UpdatedAt:     now.Add(-time.Duration(i+j) * time.Second),
				LastSequence:  int64(j + 1),
			})
		}
	}
	return projects, workspaces, sessions
}

func startSidebarBench(b *testing.B, nWorkspaces, sessionsPerWS int) (*nsgotest.App, *state.AppState, []protocol.SessionSnapshot) {
	b.Helper()
	projects, workspaces, sessions := seedSidebarBenchData(nWorkspaces, sessionsPerWS)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(workspaces[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(320, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s, sessions
}

// BenchmarkSidebarSessionsUpdate300 measures reactive update cost of a mounted 300-workspace / 900-session sidebar when sessions update.
func BenchmarkSidebarSessionsUpdate300(b *testing.B) {
	app, s, sessions := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(100 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkSidebarSelectSwitch300 measures reactive update cost of switching SelectedWorkspaceID in a 300-workspace sidebar.
func BenchmarkSidebarSelectSwitch300(b *testing.B) {
	app, s, _ := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		id := fmt.Sprintf("ws-%04d", i%300)
		app.Post(func() { s.SelectedWorkspaceID.Set(id) })
		app.Settle()
	}
}

// BenchmarkSidebarRowStates300 measures toggling picked selection, keyboard cursor, and snooze menu across 300 mounted sidebar rows.
func BenchmarkSidebarRowStates300(b *testing.B) {
	app, s, _ := startSidebarBench(b, 300, 3)
	pickedSets := make([][]string, 10)
	for k := range pickedSets {
		set := make([]string, 20)
		for j := range set {
			set[j] = fmt.Sprintf("ws-%04d", (k*17+j)%300)
		}
		pickedSets[k] = set
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cur := fmt.Sprintf("ws-%04d", i%300)
		picked := pickedSets[i%len(pickedSets)]
		app.Post(func() {
			s.Shell.SidebarCursor.Set(cur)
			s.Shell.SelectedWorkspaceIDs.Set(picked)
		})
		app.Settle()
	}
}

// BenchmarkShortcutSessions300WS900 measures building workbench shortcut sessions across 300 workspaces / 900 sessions.
func BenchmarkShortcutSessions300WS900(b *testing.B) {
	projects, workspaces, sessions := seedSidebarBenchData(300, 3)
	sections := make([]state.SidebarSection, len(projects))
	for i, p := range projects {
		sections[i] = state.SidebarSection{Kind: "project", Key: "project:" + p.ID, Name: p.Name, ProjectID: p.ID}
	}
	for i := range workspaces {
		slot := i % len(projects)
		sections[slot].Workspaces = append(sections[slot].Workspaces, workspaces[i])
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []shortcutSession
	for range b.N {
		sink = shortcutSessions(sections, sessions)
	}
	if len(sink) == 0 {
		b.Fatal("expected shortcut sessions")
	}
}

// BenchmarkMatchingSessions300WS900 measures sidebar session search across 300 workspaces / 900 sessions.
func BenchmarkMatchingSessions300WS900(b *testing.B) {
	projects, workspaces, sessions := seedSidebarBenchData(300, 3)
	for i := range sessions {
		sessions[i].LastUserText = fmt.Sprintf("Investigate latency spike in worker %d", i)
		sessions[i].LastAssistantText = fmt.Sprintf("Found bottleneck in handler %d and verified fix.", i)
	}
	sections := make([]state.SidebarSection, len(projects))
	for i, p := range projects {
		sections[i] = state.SidebarSection{Kind: "project", Key: "project:" + p.ID, Name: p.Name, ProjectID: p.ID}
	}
	for i := range workspaces {
		slot := i % len(projects)
		sections[slot].Workspaces = append(sections[slot].Workspaces, workspaces[i])
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []sessionHit
	for range b.N {
		sink = matchingSessions("bottleneck", sections, sessions)
	}
	if len(sink) == 0 {
		b.Fatal("expected session hits")
	}
}

// BenchmarkSidebarWorkbenchSessionsUpdate300 measures reactive update cost of a mounted Workbench sidebar with 300 workspaces / 900 sessions when a session updates.
func BenchmarkSidebarWorkbenchSessionsUpdate300(b *testing.B) {
	projects, workspaces, sessions := seedSidebarBenchData(300, 3)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(workspaces[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(320, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(100 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

func TestPass12ShortcutSessionsAndGroupsParity(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	sections := []state.SidebarSection{
		{
			Key: "project:p1", Kind: "project",
			Workspaces: []protocol.Workspace{
				{ID: "ws-1", Title: "Alpha"},
				{ID: "ws-2", Title: "Beta"},
			},
		},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "s-old", WorkspaceID: "ws-1", Title: "Shared", Status: protocol.SessionStatusIdle, UpdatedAt: t0.Add(-5 * time.Minute)},
		{ID: "s-dup", WorkspaceID: "ws-2", Title: "Shared", Status: protocol.SessionStatusRunning, UpdatedAt: t0.Add(-1 * time.Minute)},
		{ID: "s-arch", WorkspaceID: "ws-1", Title: "Archived", Archived: true, UpdatedAt: t0},
		{ID: "s-side", WorkspaceID: "ws-1", Title: "Side", SideChatOf: "s-old", UpdatedAt: t0},
		{ID: "s-sub", WorkspaceID: "ws-1", Title: "Sub", ParentSessionID: "s-old", UpdatedAt: t0},
		{ID: "s-fail", WorkspaceID: "ws-1", Title: "Broken", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: t0.Add(-2 * time.Minute)},
		{ID: "s-hidden", WorkspaceID: "ws-999", Title: "Hidden", UpdatedAt: t0},
	}
	got := shortcutSessions(sections, sessions)
	if len(got) != 3 {
		t.Fatalf("len(shortcutSessions) = %d, want 3: %+v", len(got), got)
	}
	if got[0].id != "s-dup" || !got[0].qualify || got[1].id != "s-fail" || got[1].qualify || got[2].id != "s-old" || !got[2].qualify {
		t.Fatalf("unexpected shortcutSessions order/qualify: %+v", got)
	}
	groups := groupShortcutSessions(got, map[string]bool{"s-old": true, "s-fail": true})
	// Failed session stays in attention even when pinned.
	if len(groups[shortcutGroupAttention]) != 1 || groups[shortcutGroupAttention][0].id != "s-fail" {
		t.Fatalf("attention group = %+v", groups[shortcutGroupAttention])
	}
	if len(groups[shortcutGroupPinned]) != 1 || groups[shortcutGroupPinned][0].id != "s-old" {
		t.Fatalf("pinned group = %+v", groups[shortcutGroupPinned])
	}
	if len(groups[shortcutGroupRunning]) != 1 || groups[shortcutGroupRunning][0].id != "s-dup" {
		t.Fatalf("running group = %+v", groups[shortcutGroupRunning])
	}
	if len(groups[shortcutGroupRecent]) != 0 {
		t.Fatalf("recent group = %+v", groups[shortcutGroupRecent])
	}
	if !equalShortcutGroups(groups, groupShortcutSessions(got, map[string]bool{"s-old": true, "s-fail": true})) {
		t.Fatal("expected equalShortcutGroups to return true")
	}
}

func TestPass17OverviewRecentParity(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	rows := []overviewRow{
		{id: "closed", open: false, bucket: protocol.BucketDone, since: now},
		{id: "running", open: true, bucket: protocol.BucketRunning, since: now},
		{id: "tie-1", open: true, bucket: protocol.BucketDone, since: now.Add(-2 * time.Minute)},
		{id: "tie-2", open: true, bucket: protocol.BucketDone, since: now.Add(-2 * time.Minute)},
		{id: "oldest", open: true, bucket: protocol.BucketDone, since: now.Add(-30 * time.Minute)},
		{id: "newest", open: true, bucket: protocol.BucketDone, since: now.Add(-1 * time.Minute)},
		{id: "tie-3", open: true, bucket: protocol.BucketDone, since: now.Add(-2 * time.Minute)},
		{id: "mid", open: true, bucket: protocol.BucketDone, since: now.Add(-5 * time.Minute)},
		{id: "zero", open: true, bucket: protocol.BucketDone},
	}
	got := recent(rows)
	want := []string{"newest", "tie-1", "tie-2", "tie-3", "mid"}
	if len(got) != len(want) {
		t.Fatalf("len(recent) = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].id != want[i] {
			t.Fatalf("recent[%d].id = %q, want %q (all=%+v)", i, got[i].id, want[i], got)
		}
	}
	// Tie-breaking when more than overviewRecent rows share the exact same timestamp.
	ties := make([]overviewRow, 8)
	for i := range ties {
		ties[i] = overviewRow{id: fmt.Sprintf("t-%d", i), open: true, bucket: protocol.BucketDone, since: now}
	}
	gotTies := recent(ties)
	if len(gotTies) != overviewRecent {
		t.Fatalf("len(gotTies) = %d, want %d", len(gotTies), overviewRecent)
	}
	for i := range overviewRecent {
		if gotTies[i].id != fmt.Sprintf("t-%d", i) {
			t.Fatalf("gotTies[%d].id = %q, want t-%d", i, gotTies[i].id, i)
		}
	}
	// Fewer than overviewRecent eligible rows.
	if small := recent(rows[:3]); len(small) != 1 || small[0].id != "tie-1" {
		t.Fatalf("small recent = %+v", small)
	}
	if empty := recent(rows[:2]); len(empty) != 0 {
		t.Fatalf("empty recent = %+v", empty)
	}
}

func BenchmarkOverviewRecent900(b *testing.B) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	rows := make([]overviewRow, 900)
	for i := range rows {
		bucket := protocol.BucketDone
		if i%5 == 0 {
			bucket = protocol.BucketRunning
		}
		rows[i] = overviewRow{
			id:     fmt.Sprintf("se-%04d", i),
			title:  fmt.Sprintf("Session %d", i),
			open:   true,
			bucket: bucket,
			since:  now.Add(-time.Duration((i*37)%900) * time.Minute),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []overviewRow
	for range b.N {
		sink = recent(rows)
	}
	if len(sink) != overviewRecent {
		b.Fatalf("got %d recent rows, want %d", len(sink), overviewRecent)
	}
}

func TestPass18MatchingSessionsParity(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	sections := []state.SidebarSection{
		{
			Key: "project:p1", Kind: "project",
			Workspaces: []protocol.Workspace{{ID: "ws-1", Title: "Alpha"}},
		},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "s-title", WorkspaceID: "ws-1", Title: "Fix bottleneck in parser", LastUserText: "help", LastAssistantText: "done", UpdatedAt: t0.Add(-1 * time.Minute)},
		{ID: "s-user", WorkspaceID: "ws-1", Title: "Refactor", LastUserText: "Investigate bottleneck in worker", LastAssistantText: "ok", UpdatedAt: t0.Add(-2 * time.Minute)},
		{ID: "s-asst", WorkspaceID: "ws-1", Title: "Perf", LastUserText: "profile", LastAssistantText: "Found bottleneck in handler", UpdatedAt: t0.Add(-3 * time.Minute)},
		{ID: "s-derived", WorkspaceID: "ws-1", Title: "  ", LastUserText: "bottleneck in cache", LastAssistantText: "fixed", UpdatedAt: t0.Add(-4 * time.Minute)},
		{ID: "s-multi", WorkspaceID: "ws-1", Title: "Worker", LastUserText: "check bottleneck", LastAssistantText: "all green", UpdatedAt: t0.Add(-5 * time.Minute)},
		{ID: "s-hidden", WorkspaceID: "ws-999", Title: "bottleneck", UpdatedAt: t0},
		{ID: "s-arch", WorkspaceID: "ws-1", Title: "bottleneck", Archived: true, UpdatedAt: t0},
	}
	hits := matchingSessions("bottleneck", sections, sessions)
	if len(hits) != 5 {
		t.Fatalf("len(hits) = %d, want 5: %+v", len(hits), hits)
	}
	if hits[0].id != "s-title" || hits[0].excerpt != "" {
		t.Errorf("hit[0] = %+v, want s-title with empty excerpt", hits[0])
	}
	if hits[1].id != "s-user" || hits[1].excerpt == "" {
		t.Errorf("hit[1] = %+v, want s-user with excerpt", hits[1])
	}
	if hits[2].id != "s-asst" || hits[2].excerpt == "" {
		t.Errorf("hit[2] = %+v, want s-asst with excerpt", hits[2])
	}
	if hits[3].id != "s-derived" || hits[3].excerpt != "" {
		t.Errorf("hit[3] = %+v, want s-derived with empty excerpt (matched derived title)", hits[3])
	}
	multi := matchingSessions("worker bottleneck", sections, sessions)
	if len(multi) != 2 || multi[0].id != "s-user" || multi[1].id != "s-multi" {
		t.Fatalf("multi hits = %+v", multi)
	}
}
