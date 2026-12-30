package sidebar

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEqualSidebarSectionAndWorkspace(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	w1 := protocol.Workspace{
		ID:        "ws-1",
		Title:     "Alpha",
		UpdatedAt: now,
		LabelIDs:  []string{"l1"},
		CheckoutStatus: &protocol.CheckoutStatus{
			Additions: 5,
			Deletions: 2,
		},
	}
	w2 := w1
	w2.LabelIDs = []string{"l1"}
	w2.CheckoutStatus = &protocol.CheckoutStatus{Additions: 5, Deletions: 2}
	if !state.EqualWorkspace(w1, w2) {
		t.Fatal("expected equal workspaces")
	}

	w2.CheckoutStatus.Additions = 6
	if state.EqualWorkspace(w1, w2) {
		t.Fatal("expected CheckoutStatus.Additions change to be detected")
	}

	w2.CheckoutStatus.Additions, w2.CheckoutStatus.Unmerged = 5, 1
	if state.EqualWorkspace(w1, w2) {
		t.Fatal("expected CheckoutStatus.Unmerged change to be detected")
	}

	// Nil vs non-nil Depth map changes nested rendering mode in sidebarSection.
	secFlat := state.SidebarSection{Key: "project:p1", Workspaces: []protocol.Workspace{w1}}
	secNested := state.SidebarSection{Key: "project:p1", Workspaces: []protocol.Workspace{w1}, Depth: map[string]int{}}
	if state.EqualSidebarSection(secFlat, secNested) {
		t.Fatal("expected nil vs non-nil Depth map to be treated as unequal")
	}
}

func TestEachFuncWorkspaceRowO1Invalidation(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	rows := make([]protocol.Workspace, 30)
	for i := range rows {
		rows[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%02d", i),
			Title:     fmt.Sprintf("WS %d", i),
			UpdatedAt: now,
			CheckoutStatus: &protocol.CheckoutStatus{
				Additions: i,
			},
		}
	}
	reads := map[string]int{}
	var sig *core.Signal[[]protocol.Workspace]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sig = core.NewSignalFunc(cx, rows, nil)
		return core.View{Children: []core.Node{
			core.EachFunc(sig.Get, func(w protocol.Workspace) string { return w.ID }, state.EqualWorkspace,
				func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
					return core.Text{ContentFunc: func() string {
						w := item()
						reads[w.ID]++
						return w.Title
					}}
				}),
		}}
	})
	app.Settle()

	next := make([]protocol.Workspace, len(rows))
	copy(next, rows)
	next[0].Title = "WS 0 updated"
	app.Post(func() { sig.Set(next) })
	app.Settle()

	for k, n := range reads {
		want := 1
		if k == "ws-00" {
			want = 2
		}
		if n != want {
			t.Fatalf("row %s reads = %d, want %d", k, n, want)
		}
	}
}

// TestSectionsNoticeUnmergedCommits has the daemon read a checkout again after a commit or a merge, which changes neither the record of the workspace nor its lines.
func TestSectionsNoticeUnmergedCommits(t *testing.T) {
	with := func(unmerged int, base string) []state.SidebarSection {
		return []state.SidebarSection{{Workspaces: []protocol.Workspace{{ID: "w", CheckoutStatus: &protocol.CheckoutStatus{Unmerged: unmerged, BaseBranch: base}}}}}
	}
	if !SidebarSectionsEqual(with(2, "main"), with(2, "main")) {
		t.Error("the same sections count as changed")
	}
	if SidebarSectionsEqual(with(0, "main"), with(2, "main")) {
		t.Error("the row does not hear of commits that are not merged")
	}
	if SidebarSectionsEqual(with(2, "main"), with(2, "release")) {
		t.Error("the row does not hear of another base branch")
	}
}
