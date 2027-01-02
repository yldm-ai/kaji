//go:build !js

package spaces

import (
	"cmp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPhoneSpacesStatusGlanceFiltersInOneTap(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-wait", ProjectID: "kaji", Title: "Approve deploy", CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)},
		protocol.Workspace{ID: "w-run", ProjectID: "kaji", Title: "Run tests", CreatedAt: now.Add(-4 * time.Minute), UpdatedAt: now.Add(-4 * time.Minute)},
		protocol.Workspace{ID: "w-fail", ProjectID: "billing", Title: "Fix invoice", CreatedAt: now.Add(-6 * time.Minute), UpdatedAt: now.Add(-6 * time.Minute)},
		protocol.Workspace{ID: "w-unread", ProjectID: "billing", Title: "Review diff", CreatedAt: now.Add(-8 * time.Minute), UpdatedAt: now.Add(-8 * time.Minute)},
	)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "billing", Name: "billing-api"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "s-wait", WorkspaceID: "w-wait", ProjectID: "kaji", Provider: "claude", Title: "Approve deploy", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1"}}, UpdatedAt: now.Add(-2 * time.Minute)},
			{ID: "s-run", WorkspaceID: "w-run", ProjectID: "kaji", Provider: "codex", Title: "Run tests", Status: protocol.SessionStatusRunning, UpdatedAt: now.Add(-4 * time.Minute)},
			{ID: "s-fail", WorkspaceID: "w-fail", ProjectID: "billing", Provider: "claude", Title: "Fix invoice", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: now.Add(-6 * time.Minute)},
			{ID: "s-unread", WorkspaceID: "w-unread", ProjectID: "billing", Provider: "gemini", Title: "Review diff", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: now.Add(-8 * time.Minute)},
		})
	})
	app.WaitFor("id:spaces-glance", 3*time.Second)
	app.WaitFor("id:spaces-glance-all >> text:4", 2*time.Second)
	app.WaitFor("id:spaces-glance-waiting >> text:1", 2*time.Second)
	app.WaitFor("id:spaces-glance-running >> text:1", 2*time.Second)
	app.WaitFor("id:spaces-glance-failed >> text:1", 2*time.Second)
	app.WaitFor("id:spaces-glance-unread >> text:1", 2*time.Second)

	// One tap filters to waiting tasks only.
	app.Press("id:spaces-glance-waiting")
	app.WaitFor("id:ws-row-w-wait", 2*time.Second)
	app.WaitForGone("id:ws-row-w-run", 2*time.Second)
	app.WaitForGone("id:ws-row-w-fail", 2*time.Second)
	app.WaitForGone("id:ws-row-w-unread", 2*time.Second)

	// Tapping running switches the status filter cleanly.
	app.Press("id:spaces-glance-running")
	app.WaitFor("id:ws-row-w-run", 2*time.Second)
	app.WaitForGone("id:ws-row-w-wait", 2*time.Second)

	// Tapping the active status pill again clears the filter.
	app.Press("id:spaces-glance-running")
	app.WaitFor("id:ws-row-w-wait", 2*time.Second)
	app.WaitFor("id:ws-row-w-fail", 2*time.Second)
	app.WaitFor("id:ws-row-w-unread", 2*time.Second)
}

func TestPhoneSpacesProjectsCardsFilterAndStartEmptyProject(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-kaji", ProjectID: "kaji", Title: "Fix auth", CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)},
		protocol.Workspace{ID: "w-bill", ProjectID: "billing", Title: "Cursor pages", CreatedAt: now.Add(-3 * time.Minute), UpdatedAt: now.Add(-3 * time.Minute)},
	)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{
			{ID: "kaji", Name: "kaji"},
			{ID: "billing", Name: "billing-api"},
			{ID: "docs", Name: "docs-site"},
		})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "s-kaji", WorkspaceID: "w-kaji", ProjectID: "kaji", Provider: "claude", Title: "Fix auth", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1"}}, UpdatedAt: now.Add(-2 * time.Minute)},
			{ID: "s-bill", WorkspaceID: "w-bill", ProjectID: "billing", Provider: "codex", Title: "Cursor pages", Status: protocol.SessionStatusRunning, UpdatedAt: now.Add(-3 * time.Minute)},
		})
	})
	app.WaitFor("id:spaces-projects", 3*time.Second)
	app.WaitFor("id:spaces-project-card-kaji >> text:1 waiting", 2*time.Second)
	app.WaitFor("id:spaces-project-card-billing >> text:1 running", 2*time.Second)
	app.WaitFor("id:spaces-project-card-docs >> text:No active tasks", 2*time.Second)

	// One tap on a project with tasks filters the list to that project.
	app.Press("id:spaces-project-card-billing")
	app.WaitFor("id:spaces-project-filter >> text:billing-api", 2*time.Second)
	app.WaitFor("id:ws-row-w-bill", 2*time.Second)
	app.WaitForGone("id:ws-row-w-kaji", 2*time.Second)

	// Clearing the project filter restores all projects.
	app.Press("id:spaces-project-filter-clear")
	app.WaitFor("id:ws-row-w-kaji", 2*time.Second)

	// One tap on a project with zero active tasks opens Compose for that project directly.
	app.Press("id:spaces-project-card-docs")
	app.Settle()
	nav := navigation.Of(s.Shell)
	if !nav.ComposeOpen.Get() || nav.ComposeTo.Get().Project != "docs" {
		t.Fatalf("empty project card opened compose=%v target=%+v", nav.ComposeOpen.Get(), nav.ComposeTo.Get())
	}

	// Dedicated + button on a project card opens Compose for that project in one tap.
	app.Post(func() { nav.CloseCompose() })
	app.Settle()
	app.Press("id:spaces-project-new-kaji")
	app.Settle()
	if !nav.ComposeOpen.Get() || nav.ComposeTo.Get().Project != "kaji" {
		t.Fatalf("project + button opened compose=%v target=%+v", nav.ComposeOpen.Get(), nav.ComposeTo.Get())
	}
}

func TestPhoneSpacesRecentTasksRankAndOneTapOpen(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-idle", ProjectID: "kaji", Title: "Old cleanup", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour)},
		protocol.Workspace{ID: "w-wait", ProjectID: "kaji", Title: "kaji/workspace-1111", Branch: "kaji/workspace-1111", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)},
		protocol.Workspace{ID: "w-fail", ProjectID: "billing", Title: "Fix CI build", CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute)},
		protocol.Workspace{ID: "w-unread", ProjectID: "billing", Title: "Review API diff", CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)},
	)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "billing", Name: "billing-api"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "s-wait", WorkspaceID: "w-wait", ProjectID: "kaji", Provider: "claude", Title: "Approve database migration", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1"}}, UpdatedAt: now.Add(-5 * time.Minute)},
			{ID: "s-fail", WorkspaceID: "w-fail", ProjectID: "billing", Provider: "codex", Title: "Fix CI build", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: now.Add(-10 * time.Minute)},
			{ID: "s-unread", WorkspaceID: "w-unread", ProjectID: "billing", Provider: "claude", Title: "Review API diff", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: now.Add(-2 * time.Minute)},
		})
		s.RemoteSessions.Set(map[string]state.RemoteHost{
			"far": {
				ID: "far", Name: "Build Box", ServerID: "s-far", Hub: true, Status: state.RemoteOnline,
				Workspaces: []protocol.Workspace{{ID: "r-run", Title: "kaji/workspace-9999", Branch: "kaji/workspace-9999", UpdatedAt: now.Add(-1 * time.Minute)}},
				Sessions:   []protocol.SessionSnapshot{{ID: "rs-1", WorkspaceID: "r-run", Provider: "codex", Title: "Deploy staging build", Status: protocol.SessionStatusRunning, UpdatedAt: now.Add(-1 * time.Minute)}},
			},
		})
	})
	app.WaitFor("id:spaces-recent", 3*time.Second)
	app.WaitFor("id:spaces-recent-row-local-w-wait >> text:Approve database migration", 2*time.Second)
	app.WaitFor("id:spaces-recent-row-host-far-r-run >> text:Deploy staging build", 2*time.Second)
	app.WaitFor("id:host-ws-row-far-r-run >> text:Deploy staging build", 2*time.Second)
	app.WaitFor("id:host-ws-row-far-r-run >> text:Working", 2*time.Second)

	if app.Exists("id:spaces-recent-row-local-w-idle") {
		t.Fatal("idle workspace displaced urgent/active tasks in recent tasks")
	}

	y := func(id string) core.Points { return app.Find("id:" + id).WindowFrame().Origin.Y }
	order := []string{
		"spaces-recent-row-local-w-wait",
		"spaces-recent-row-local-w-fail",
		"spaces-recent-row-host-far-r-run",
		"spaces-recent-row-local-w-unread",
	}
	for i := 0; i < len(order)-1; i++ {
		if y(order[i]) >= y(order[i+1]) {
			t.Fatalf("recent task order wrong: %s (%v) is not above %s (%v)", order[i], y(order[i]), order[i+1], y(order[i+1]))
		}
	}

	// One tap opens the workspace directly.
	app.Press("id:spaces-recent-row-local-w-wait")
	app.Settle()
	if got := s.SelectedWorkspaceID.Get(); got != "w-wait" {
		t.Fatalf("recent task tap opened workspace %q, want w-wait", got)
	}
}

// The pills count what the list shows, whatever leaves workspaces out of it.
func TestPhoneSpacesStatusGlanceCountsTheList(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-one", ProjectID: "kaji", Title: "One", LabelIDs: []string{"l-red"}, CreatedAt: now, UpdatedAt: now},
		protocol.Workspace{ID: "w-two", ProjectID: "billing", Title: "Two", CreatedAt: now, UpdatedAt: now},
		protocol.Workspace{ID: "w-cli", ProjectID: "kaji", Title: "Three", CreatedBy: protocol.ProvenanceCLI, CreatedAt: now, UpdatedAt: now},
	)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "billing", Name: "billing-api"}})
		s.Labels.Set([]protocol.WorkspaceLabel{{ID: "l-red", Name: "Red"}})
		var sessions []protocol.SessionSnapshot
		for _, id := range []string{"one", "two", "cli"} {
			sessions = append(sessions, protocol.SessionSnapshot{ID: "s-" + id, WorkspaceID: "w-" + id, Provider: "codex", Status: protocol.SessionStatusRunning, UpdatedAt: now})
		}
		s.Sessions.Set(sessions)
	})
	check := func(what, n string, rows ...string) {
		t.Helper()
		app.WaitFor("id:spaces-glance-all >> text:"+n, 3*time.Second)
		app.WaitFor("id:spaces-glance-running >> text:"+n, 3*time.Second)
		for _, id := range []string{"w-one", "w-two", "w-cli"} {
			if shown := app.Exists("id:ws-row-" + id); shown != slices.Contains(rows, id) {
				t.Errorf("%s: row %s shows = %v", what, id, shown)
			}
		}
	}
	check("everything", "3", "w-one", "w-two", "w-cli")
	app.Post(func() { s.Shell.ToggleProvenanceFilter(state.SidebarHideCLI) })
	check("without the command line's", "2", "w-one", "w-two")
	app.Post(func() { s.SelectedLabelID.Set("l-red") })
	check("with a label", "1", "w-one")
}

// The title counts what the list holds without a filter, as the pill for all does: by status that includes the archived ones under Done, and by project it does not.
func TestPhoneSpacesTitleCountsAsTheListDoes(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-one", Title: "One", CreatedAt: now, UpdatedAt: now},
		protocol.Workspace{ID: "w-old", Title: "Old", Archived: true, CreatedAt: now, UpdatedAt: now},
	)
	app.Post(func() {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s-one", WorkspaceID: "w-one", Provider: "codex", Status: protocol.SessionStatusRunning, UpdatedAt: now}})
	})
	for grouping, n := range map[string]string{state.SidebarGroupStatus: "2", state.SidebarGroupProject: "1"} {
		app.Post(func() { _ = s.Shell.SidebarGrouping.Set(grouping) })
		app.WaitFor("id:spaces-glance-all >> text:"+n, 3*time.Second)
		app.WaitFor("text:Workspaces · "+n, 3*time.Second)
	}
}

func TestSpacesOverviewHelpersParity(t *testing.T) {
	pairs := [][4]string{
		{"a", "b", "a", "b"},
		{"a", "b", "a", "c"},
		{"a", "b-c", "a-b", "c"},
		{"host1", "ws10", "host1", "ws2"},
		{"", "ws1", "h", "ws1"},
		{"alpha", "", "alpha", "a"},
		{"a-b", "c", "a", "b-c"},
	}
	for _, p := range pairs {
		got := compareHostKey(p[0], p[1], p[2], p[3])
		want := cmp.Compare(p[0]+"-"+p[1], p[2]+"-"+p[3])
		if got != want {
			t.Errorf("compareHostKey(%q,%q,%q,%q) = %d, want %d", p[0], p[1], p[2], p[3], got, want)
		}
	}

	names := []string{"", "Alpha", "alpha", "beta", "BETA", "alpha-2", "Café", "café", "日本語", "Über", "über"}
	for _, a := range names {
		for _, b := range names {
			got := compareFoldName(a, b)
			want := cmp.Compare(strings.ToLower(a), strings.ToLower(b))
			if got != want {
				t.Errorf("compareFoldName(%q, %q) = %d, want %d", a, b, got, want)
			}
		}
	}
}

// A tap on a card shows the workspaces that it counts, so it leaves out what the list hides.
func TestPhoneSpacesProjectCardsCountTheList(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-one", ProjectID: "kaji", Title: "One", CreatedAt: now, UpdatedAt: now},
		protocol.Workspace{ID: "w-cli", ProjectID: "billing", Title: "Two", CreatedBy: protocol.ProvenanceCLI, CreatedAt: now, UpdatedAt: now},
	)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "billing", Name: "billing-api"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "s-one", WorkspaceID: "w-one", Provider: "codex", Status: protocol.SessionStatusRunning, UpdatedAt: now},
			{ID: "s-cli", WorkspaceID: "w-cli", Provider: "codex", Status: protocol.SessionStatusRunning, UpdatedAt: now},
		})
	})
	app.WaitFor("id:spaces-project-card-billing >> text:1 running", 3*time.Second)
	app.Post(func() { s.Shell.ToggleProvenanceFilter(state.SidebarHideCLI) })
	app.WaitForGone("id:ws-row-w-cli", 3*time.Second)
	app.WaitFor("id:spaces-project-card-billing >> text:No active tasks", 3*time.Second)
	app.Find("id:spaces-project-card-kaji >> text:1 running")
}

// Folding a parent changes nothing about what its group says waits: what a filter leaves out of the list stays out, also under the folded parent.
func TestAFoldedParentTellsOnlyWhatTheListShows(t *testing.T) {
	hidden := spaceOf("cli", "lead", false)
	hidden.CreatedBy = protocol.ProvenanceCLI
	lead, child := spaceOf("lead", "", false), spaceOf("child", "lead", false)
	lead.LabelIDs, child.LabelIDs = []string{"l-red"}, []string{"l-red"}
	lead.Title, child.Title = "Wide lead", "Wide child"
	app, s := startSpacesOf(t, true, lead, child, hidden)
	app.Post(func() {
		s.Labels.Set([]protocol.WorkspaceLabel{{ID: "l-red", Name: "Red"}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s-cli", WorkspaceID: "cli", Provider: "codex", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "ask"}}, UpdatedAt: time.Now()}})
	})
	// The number of rows changes, what waits does not.
	head := func() bool {
		return strings.HasSuffix(app.Find("id:sidebar-section-project:kaji").Props.Label, ", 1 waiting")
	}
	check := func(what string, tells bool) {
		t.Helper()
		app.Settle()
		if shown := app.Exists("id:ws-row-cli"); shown != tells {
			t.Fatalf("%s: the row shows = %v, want %v", what, shown, tells)
		}
		if head() != tells {
			t.Errorf("%s: the group tells that something waits = %v, want %v", what, !tells, tells)
		}
		app.Press("id:ws-tree-toggle-lead")
		app.Settle()
		if head() != tells {
			t.Errorf("%s: with a folded parent the group tells that something waits = %v, want %v", what, !tells, tells)
		}
		if told := app.Exists("id:ws-tree-waits-lead"); told != tells {
			t.Errorf("%s: the folded parent tells that something waits = %v, want %v", what, told, tells)
		}
		app.Press("id:ws-tree-toggle-lead")
		app.Settle()
	}
	check("everything", true)
	app.Post(func() { s.Shell.ToggleProvenanceFilter(state.SidebarHideCLI) })
	check("without the command line's", false)
	app.Post(func() {
		s.Shell.ToggleProvenanceFilter(state.SidebarHideCLI)
		s.SelectedLabelID.Set("l-red")
	})
	check("with a label", false)
	app.Post(func() {
		s.SelectedLabelID.Set("")
		s.SidebarFilter.Set("wide")
	})
	check("with a search", false)
}

// A session that stopped after saying what it needs is blocked here too, on this computer and on another one, and so is what waits on a computer that is away. None of them is unread.
func TestPhoneSpacesShowWhatIsBlocked(t *testing.T) {
	clock := core.NewManualClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	now := clock.Now()
	app, s := startSpacesOn(t, clock, false,
		protocol.Workspace{ID: "w-stuck", ProjectID: "kaji", Title: "Deploy", CreatedAt: now, UpdatedAt: now},
		protocol.Workspace{ID: "w-unread", ProjectID: "kaji", Title: "Review", CreatedAt: now, UpdatedAt: now},
	)
	needs := &protocol.SessionProgress{Phase: "blocked", Needs: []protocol.SessionNeed{{Kind: protocol.NeedInput, Text: "The password of the registry", Since: now}}}
	stuckOne := func(id, ws string) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, WorkspaceID: ws, Provider: "codex", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, Progress: needs, UpdatedAt: now}
	}
	if got := protocol.SessionHookState(stuckOne("s", "w")); got != protocol.HookStateBlocked {
		t.Fatalf("the sample session is %s, want blocked", got)
	}
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "docs", Name: "docs"}})
		s.Sessions.Set([]protocol.SessionSnapshot{stuckOne("s-stuck", "w-stuck"),
			{ID: "s-unread", WorkspaceID: "w-unread", Provider: "codex", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: now}})
		s.RemoteSessions.Set(map[string]state.RemoteHost{
			"far": {ID: "far", Name: "Build Box", ServerID: "s-far", Hub: true, Status: state.RemoteOnline,
				Workspaces: []protocol.Workspace{{ID: "r-stuck", Title: "Ship", UpdatedAt: now}}, Sessions: []protocol.SessionSnapshot{stuckOne("rs", "r-stuck")}},
			"gone": {ID: "gone", Name: "Laptop", ServerID: "s-gone", Hub: true, Status: state.RemoteOffline,
				Workspaces: []protocol.Workspace{{ID: "g-ask", Title: "Ask", UpdatedAt: now}}, Sessions: []protocol.SessionSnapshot{{ID: "gs", WorkspaceID: "g-ask", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}, UpdatedAt: now}}},
		})
	})
	app.WaitFor("id:spaces-glance-blocked >> text:3", 3*time.Second)
	app.WaitFor("id:spaces-glance-unread >> text:1", 2*time.Second)
	if app.Exists("id:spaces-glance-waiting") {
		t.Error("something counts as waiting for an answer")
	}
	for _, row := range []string{"ws-row-w-stuck", "host-ws-row-far-r-stuck", "spaces-recent-row-local-w-stuck", "spaces-recent-row-host-far-r-stuck"} {
		app.WaitFor("id:"+row+" >> text:Blocked", 2*time.Second)
	}
	app.WaitFor("id:spaces-project-card-kaji >> text:1 blocked · 1 unread", 2*time.Second)

	app.Press("id:spaces-glance-blocked")
	app.WaitForGone("id:ws-row-w-unread", 2*time.Second)
	for _, row := range []string{"ws-row-w-stuck", "host-ws-row-far-r-stuck", "host-ws-row-gone-g-ask"} {
		app.WaitFor("id:"+row, 2*time.Second)
	}
}
