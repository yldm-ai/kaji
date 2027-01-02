//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFleetTellsWorkspacesOfOneBranchApart has two workspaces in the folder of a repository, which are both called after its branch.
func TestFleetTellsWorkspacesOfOneBranchApart(t *testing.T) {
	now := time.Now()
	stats := BuildFleetSessionStats([]protocol.SessionSnapshot{
		{ID: "a", WorkspaceID: "w1", Title: "Fix the login", UpdatedAt: now},
		{ID: "b", WorkspaceID: "w1", Title: "Older work", UpdatedAt: now.Add(-time.Hour)},
		{ID: "c", WorkspaceID: "w1", Title: "A subagent", ParentSessionID: "a", UpdatedAt: now.Add(time.Hour)},
		{ID: "d", WorkspaceID: "w1", Title: "A side chat", SideChatOf: "a", UpdatedAt: now.Add(time.Hour)},
		{ID: "e", WorkspaceID: "w2", Title: "Write the notes", UpdatedAt: now},
		{ID: "f", WorkspaceID: "w3", Title: "Not the name", UpdatedAt: now},
	})
	workspaces := []protocol.Workspace{
		{ID: "w1", Title: "main", Branch: "main"},
		{ID: "w2", Title: "main", Branch: "main"},
		{ID: "w3", Title: "Payments", TitleSource: protocol.TitleSourceUser, Branch: "main"},
	}
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		var nodes []core.Node
		for _, w := range workspaces {
			item := func() fleetWorkspace { return fleetWorkspace{Workspace: w} }
			of := func() fleetWSStats { return stats[w.ID] }
			nodes = append(nodes,
				fleetWorkspaceRow(cx, s, item, func(*core.Scope, string) func() fleetWSStats { return of }, func() bool { return false }),
				fleetWorkspaceKanbanCard(cx, s, item, of, "", ""))
		}
		return dragdrop.Area{Children: nodes}
	})
	for id, want := range map[string]string{"w1": "Fix the login", "w2": "Write the notes", "w3": "Payments"} {
		for _, place := range []string{"fleet-lane-", "kanban-card-"} {
			if !r.Exists("id:" + place + id + " >> text:" + want) {
				t.Errorf("%s%s is not called %q", place, id, want)
			}
		}
	}
}

// TestALongTitleStaysInItsLane has a window as narrow as the desktop app allows beside its sidebar.
func TestALongTitleStaysInItsLane(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		item := func() fleetWorkspace {
			return fleetWorkspace{Workspace: protocol.Workspace{ID: "w1", Title: "main", Branch: "main"}}
		}
		stats := func() fleetWSStats {
			return fleetWSStats{total: 1, title: "Fix the login redirect that loses the query string when a session has expired on a slow network"}
		}
		return fleetWorkspaceRow(cx, s, item, func(*core.Scope, string) func() fleetWSStats { return stats }, func() bool { return false })
	}, nsgotest.Size(520, 400))
	r.Settle()
	lane, title := r.Find("id:fleet-lane-w1").WindowFrame(), r.Find("id:fleet-title-w1").WindowFrame()
	if end, edge := title.Origin.X+title.Size.Width, lane.Origin.X+lane.Size.Width; end > edge {
		t.Errorf("the title ends at %v, past the lane at %v", end, edge)
	}
}
