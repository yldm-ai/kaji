//go:build !js

package state

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass21LiveSessionsNameByWorkAndSort(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	workspaces := []protocol.Workspace{
		{ID: "ws-1", Title: "Alpha"},
		{ID: "ws-2", Title: "Beta"},
		{ID: "ws-3", Title: "Gamma"},
	}
	t1 := now.Add(-10 * time.Minute)
	t2 := now.Add(-5 * time.Minute)
	t3 := now.Add(-2 * time.Minute)
	sessions := []protocol.SessionSnapshot{
		// Single live session in ws-1 -> renamed to workspace title "Alpha".
		{ID: "s-1", WorkspaceID: "ws-1", Title: "Session 1", Status: protocol.SessionStatusRunning, TurnStartedAt: &t1},
		// Two live sessions in ws-2 -> keep their own session titles.
		{ID: "s-2a", WorkspaceID: "ws-2", Title: "First in Beta", Status: protocol.SessionStatusRunning, TurnStartedAt: &t2},
		{ID: "s-2b", WorkspaceID: "ws-2", Title: "Second in Beta", Status: protocol.SessionStatusRunning, TurnStartedAt: &t3},
		// Permission waiting in ws-3 -> sorted ahead of working sessions.
		{ID: "s-3", WorkspaceID: "ws-3", Title: "Perm Session", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", CreatedAt: t2}}},
	}
	got := liveSessionsOf("srv", workspaces, sessions, now)
	sortLive(got)
	if len(got) != 4 {
		t.Fatalf("len=%d, want 4", len(got))
	}
	// Permission first, then Working newest-started first (t3, t2, t1).
	wantOrder := []string{"s-3", "s-2b", "s-2a", "s-1"}
	wantTitles := []string{"Gamma", "Second in Beta", "First in Beta", "Alpha"}
	for i := range wantOrder {
		if got[i].ID != wantOrder[i] || got[i].Title != wantTitles[i] {
			t.Fatalf("slot %d: got (%s, %q), want (%s, %q)", i, got[i].ID, got[i].Title, wantOrder[i], wantTitles[i])
		}
	}
}

func TestPass21DiffOrderHashAndOrderedPathsParity(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "b/two.go", Status: "modified", Additions: 10, Deletions: 2},
		{Path: "b/two.go", Status: "modified", Additions: 2, Deletions: 1},
		{Path: "a/gen.pb.go", Status: "modified", Additions: 50, Deletions: 0, Generated: true},
		{Path: "a/one.go", Status: "added", Additions: 5, Deletions: 0},
		{Path: "c/three.go", Status: "deleted", Additions: 0, Deletions: 8},
	}
	// Order-independence of DiffOrderHash.
	rev := slices.Clone(files)
	slices.Reverse(rev)
	h1, h2 := DiffOrderHash(files), DiffOrderHash(rev)
	if h1 != h2 || len(h1) != 40 {
		t.Fatalf("DiffOrderHash mismatch: %q vs %q", h1, h2)
	}
	// OrderedPaths places ranked non-generated first, then tree-ordered non-generated, then generated last.
	got := OrderedPaths(files, []string{"a/gen.pb.go", "c/three.go", "missing.go"})
	want := []string{"c/three.go", "a/one.go", "b/two.go", "a/gen.pb.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("OrderedPaths = %v, want %v", got, want)
	}
	// PendingOrder detects identical effective order vs changed order.
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/repo"}})
	app.SelectedWorkspaceID.Set("ws-1")
	scope := app.DiffReview.RankScope()
	app.DiffReview.StoreRanking(scope, h1, []string{"c/three.go"}, false)
	if pending := app.DiffReview.PendingOrder(files); !slices.Equal(pending, []string{"c/three.go"}) {
		t.Fatalf("PendingOrder = %v, want [c/three.go]", pending)
	}
	app.DiffReview.ApplyPending()
	if pending := app.DiffReview.PendingOrder(files); pending != nil {
		t.Fatalf("PendingOrder after apply = %v, want nil", pending)
	}
}

func TestPass21ReviewNotesThreadsMemoReactive(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/repo"}})
	app.SelectedWorkspaceID.Set("ws-1")
	app.CheckoutStatus.Set(&protocol.CheckoutStatus{
		Cwd:         "/repo",
		PullRequest: &protocol.PullRequestInfo{Number: 9, State: "open"},
	})
	now := time.Now().UTC()
	app.ReviewNotes.pr.Set(prTimelineLoad{
		checkout: app.CheckoutID(),
		number:   9,
		timeline: &protocol.PRTimeline{Items: []protocol.PRTimelineItem{
			{ID: "c1", Kind: "review_comment", ThreadID: "t1", Path: "a.go", Line: 10, Body: "one", IsResolved: false, CreatedAt: now},
			{ID: "c2", Kind: "review_comment", ThreadID: "t2", Path: "b.go", Line: 20, Body: "two", IsResolved: true, CreatedAt: now},
		}},
	})
	if len(app.ReviewNotes.Threads()) != 2 || app.ReviewNotes.UnresolvedThreads() != 1 {
		t.Fatalf("initial threads=%d unresolved=%d", len(app.ReviewNotes.Threads()), app.ReviewNotes.UnresolvedThreads())
	}
	// Resolve t1 optimistically and confirm memo updates reactively.
	app.ReviewNotes.updateThreads(func(tl *protocol.PRTimeline) *protocol.PRTimeline {
		return WithPRThreadResolved(tl, "t1", true)
	})
	if app.ReviewNotes.UnresolvedThreads() != 0 {
		t.Fatalf("after resolve unresolved=%d, want 0", app.ReviewNotes.UnresolvedThreads())
	}
}

func TestPass21WaitingTerminalsAndPlaceBots(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	workspaces := make([]protocol.Workspace, 30)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%02d", i), Title: fmt.Sprintf("WS %02d", i), Archived: i == 25}
	}
	terms := []protocol.TerminalInfo{
		{ID: "t1", WorkspaceID: "ws-28", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}},
		{ID: "t2", WorkspaceID: "ws-25", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}}, // archived -> skipped
		{ID: "t3", WorkspaceID: "ws-03", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}},
	}
	app.Workspaces.Set(workspaces)
	app.waitingTerminals.Set(terms)
	got := app.Home.WaitingTerminals()
	if len(got) != 2 || got[0].Terminal.ID != "t1" || got[1].Terminal.ID != "t3" {
		t.Fatalf("WaitingTerminals = %+v", got)
	}

	bots := make([]protocol.Bot, 12)
	ids := make([]string, 10)
	for i := range bots {
		bots[i] = protocol.Bot{ID: fmt.Sprintf("b-%02d", i)}
	}
	for i := range ids {
		ids[i] = fmt.Sprintf("b-%02d", 9-i)
	}
	placeBots(bots, ids)
	if bots[9].Order != 1 || bots[0].Order != 10 || bots[10].Order != 0 {
		t.Fatalf("placeBots orders: b9=%d b0=%d b10=%d", bots[9].Order, bots[0].Order, bots[10].Order)
	}
}
