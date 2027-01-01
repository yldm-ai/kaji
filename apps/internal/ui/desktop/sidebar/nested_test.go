//go:build !js

package sidebar

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNestedSwitchActsOnTheRowsThatShow turns the nesting of a project's workspaces on and off while they show: the disclosure of the parent and the indent of its child follow.
func TestNestedSwitchActsOnTheRowsThatShow(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "Project"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "parent", Title: "Parent", ProjectID: "p"}, {ID: "child", Title: "Child", ProjectID: "p", ParentWorkspaceID: "parent"}})
		if err := s.Shell.SidebarGrouping.Set(state.SidebarGroupProject); err != nil {
			t.Fatal(err)
		}
		if err := s.Shell.SidebarNested.Set(false); err != nil {
			t.Fatal(err)
		}
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(300, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}))
	left := func(id string) core.Points { return app.Find("id:ws-row-" + id).WindowFrame().Origin.X }
	for _, nested := range []bool{false, true, false} {
		app.Post(func() {
			if err := s.Shell.SidebarNested.Set(nested); err != nil {
				t.Error(err)
			}
		})
		app.Settle()
		if got := app.Exists("id:ws-tree-toggle-parent"); got != nested {
			t.Errorf("nested %t: the parent offers to collapse: %t", nested, got)
		}
		if got := left("child") > left("parent"); got != nested {
			t.Errorf("nested %t: the child stands further in: %t", nested, got)
		}
	}
}

// A conversation that waits for the user stays in the list of conversations when the parent of its workspace is folded, and a filter still takes it out.
func TestAFoldedParentKeepsItsConversations(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "Project"}})
		s.Workspaces.Set([]protocol.Workspace{
			{ID: "parent", Title: "Parent", ProjectID: "p", LabelIDs: []string{"l"}},
			{ID: "child", Title: "Child", ProjectID: "p", ParentWorkspaceID: "parent"},
			{ID: "labelled", Title: "Labelled", ProjectID: "p", ParentWorkspaceID: "parent", LabelIDs: []string{"l"}},
		})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se", Title: "Approve the migration", WorkspaceID: "child", AttentionRequired: true, AttentionReason: string(protocol.AttentionPermission)}})
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(342, 840), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Find("id:sidebar-quick-se")
	app.Press("id:ws-tree-toggle-parent")
	app.Settle()
	if app.Exists("id:ws-row-child") {
		t.Fatal("the parent did not fold")
	}
	if !app.Exists("id:sidebar-quick-se") {
		t.Error("folding the parent took a waiting conversation out of the list")
	}
	app.Post(func() { s.SidebarFilter.Set("migration") })
	app.Settle()
	if !app.Exists("id:sidebar-hit-se") {
		t.Error("the search does not find a conversation in a folded workspace")
	}
	app.Post(func() {
		s.SidebarFilter.Set("")
		s.SelectedLabelID.Set("l")
	})
	app.Settle()
	if app.Exists("id:sidebar-quick-se") {
		t.Error("a label filter must still leave out the conversation")
	}
}
