package state

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func lineageIDs(list []protocol.Workspace) []string {
	ids := make([]string, len(list))
	for i, w := range list {
		ids[i] = w.ID
	}
	return ids
}

func TestNestWorkspaces(t *testing.T) {
	list := []protocol.Workspace{
		{ID: "b-worker", ParentWorkspaceID: "lead"},
		{ID: "solo"},
		{ID: "lead"},
		{ID: "a-worker", ParentWorkspaceID: "lead"},
		{ID: "sub", ParentWorkspaceID: "a-worker"},
		{ID: "orphan", ParentWorkspaceID: "archived-parent"},
	}
	rows, depth, children := NestWorkspaces(list, nil)
	if got, want := lineageIDs(rows), []string{"solo", "lead", "b-worker", "a-worker", "sub", "orphan"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if depth["lead"] != 0 || depth["b-worker"] != 1 || depth["sub"] != 2 || depth["orphan"] != 0 {
		t.Fatalf("depth %v", depth)
	}
	if children["lead"] != 2 || children["a-worker"] != 1 || children["solo"] != 0 {
		t.Fatalf("children %v", children)
	}

	rows, _, children = NestWorkspaces(list, func(id string) bool { return id == "a-worker" })
	if got, want := lineageIDs(rows), []string{"solo", "lead", "b-worker", "a-worker", "orphan"}; !slices.Equal(got, want) {
		t.Fatalf("collapsed order %v, want %v", got, want)
	}
	if children["a-worker"] != 1 {
		t.Fatalf("a collapsed parent still counts its nested workspaces: %v", children)
	}

	// A parent chain that loops (only possible in corrupt data) still shows every member.
	loop := []protocol.Workspace{{ID: "x", ParentWorkspaceID: "y"}, {ID: "y", ParentWorkspaceID: "x"}}
	if rows, _, _ := NestWorkspaces(loop, nil); len(rows) != 2 {
		t.Fatalf("loop rows %v", lineageIDs(rows))
	}
}

// TestNestedUnderIsWhatAFoldedParentHides takes all levels, but no pinned or archived workspace and no other project's, and ends in a cycle.
func TestNestedUnderIsWhatAFoldedParentHides(t *testing.T) {
	all := []protocol.Workspace{
		{ID: "p"}, {ID: "c1", ParentWorkspaceID: "p"}, {ID: "g", ParentWorkspaceID: "c1"}, {ID: "c2", ParentWorkspaceID: "p"},
		{ID: "x", ParentWorkspaceID: "y"}, {ID: "y", ParentWorkspaceID: "x"},
		{ID: "pin", ParentWorkspaceID: "p", Pinned: true}, {ID: "gone", ParentWorkspaceID: "p", Archived: true}, {ID: "far", ParentWorkspaceID: "p", ProjectID: "other"},
	}
	for id, want := range map[string]string{"p": "c1,c2,g", "c1": "g", "g": "", "x": "y", "nowhere": ""} {
		ids := lineageIDs(NestedUnder(all, id, nil))
		slices.Sort(ids)
		if got := strings.Join(ids, ","); got != want {
			t.Errorf("a folded %s hides %s, want %s", id, got, want)
		}
	}
}

func TestWorkspaceDescendantIDs(t *testing.T) {
	all := []protocol.Workspace{
		{ID: "lead"},
		{ID: "w1", ParentWorkspaceID: "lead"},
		{ID: "w2", ParentWorkspaceID: "lead", Archived: true},
		{ID: "w3", ParentWorkspaceID: "w1"},
		{ID: "other"},
	}
	if got := WorkspaceDescendantIDs(all, []string{"lead"}); !slices.Equal(got, []string{"w1", "w3"}) {
		t.Fatalf("descendants %v", got)
	}
	if got := WorkspaceDescendantIDs(all, []string{"lead", "w1"}); !slices.Equal(got, []string{"w3"}) {
		t.Fatalf("selected descendants are not repeated: %v", got)
	}
	if got := WorkspaceDescendantIDs(all, []string{"other"}); len(got) != 0 {
		t.Fatalf("leaf descendants %v", got)
	}
}

func TestWorkspaceHiddenByProvenance(t *testing.T) {
	cli := protocol.Workspace{ID: "c", CreatedBy: protocol.ProvenanceCLI}
	phone := protocol.Workspace{ID: "p", CreatedBy: protocol.ProvenanceOtherClient}
	run := protocol.Workspace{ID: "r"}
	sessions := []protocol.SessionSnapshot{{WorkspaceID: "r", Labels: map[string]string{protocol.LabelScheduleRun: "run-1"}}}
	hidden := []string{SidebarHideCLI, SidebarHideAutomation}
	if !workspaceHiddenByProvenance(cli, sessions, hidden) || !workspaceHiddenByProvenance(run, sessions, hidden) {
		t.Fatal("CLI and schedule workspaces should be hidden")
	}
	if workspaceHiddenByProvenance(phone, sessions, hidden) || workspaceHiddenByProvenance(protocol.Workspace{ID: "u"}, sessions, hidden) {
		t.Fatal("other-device and user workspaces should stay")
	}
	if workspaceHiddenByProvenance(cli, sessions, nil) {
		t.Fatal("no filter hides nothing")
	}
}

func TestNestWorkspacesKeepsDepthOfAFlatListAndOfCycles(t *testing.T) {
	// NestWorkspaces flat fast-path keeps Depth != nil and nested/collapsed/cycle parity.
	flat := []protocol.Workspace{{ID: "w1"}, {ID: "w2"}}
	rows, depth, children := NestWorkspaces(flat, nil)
	if len(rows) != 2 || depth == nil || len(depth) != 0 || len(children) != 0 {
		t.Fatalf("flat NestWorkspaces = (%d, %v, %v)", len(rows), depth, children)
	}
	nested := []protocol.Workspace{
		{ID: "p1"},
		{ID: "c1", ParentWorkspaceID: "p1"},
		{ID: "g1", ParentWorkspaceID: "c1"},
		{ID: "c2", ParentWorkspaceID: "p1"},
		{ID: "cycA", ParentWorkspaceID: "cycB"},
		{ID: "cycB", ParentWorkspaceID: "cycA"},
	}
	rows, depth, children = NestWorkspaces(nested, func(id string) bool { return id == "c1" })
	wantIDs := []string{"p1", "c1", "c2", "cycA", "cycB"}
	gotIDs := make([]string, len(rows))
	for i, w := range rows {
		gotIDs[i] = w.ID
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("nested NestWorkspaces order = %v, want %v", gotIDs, wantIDs)
	}
	if depth["p1"] != 0 || depth["c1"] != 1 || depth["c2"] != 1 || children["p1"] != 2 || children["c1"] != 1 {
		t.Fatalf("nested depth=%v children=%v", depth, children)
	}
}
