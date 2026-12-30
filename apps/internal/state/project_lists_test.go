package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workspaces called "main" of two projects can be told apart in a list.
func TestAWorkspaceIsNamedWithItsProject(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.Projects.Set([]protocol.Project{{ID: "p1", Name: "Atlas"}, {ID: "p2", Name: "Borealis"}})
	for _, c := range []struct {
		workspace protocol.Workspace
		want      string
	}{
		{protocol.Workspace{ProjectID: "p1", Title: "main"}, "Atlas · main"},
		{protocol.Workspace{ProjectID: "p2", Branch: "main"}, "Borealis · main"},
		{protocol.Workspace{ProjectID: "p1", Title: "Atlas release"}, "Atlas release"},
		{protocol.Workspace{Cwd: "/work/notes"}, "/work/notes"},
	} {
		if got := s.WorkspaceChoice(c.workspace); got != c.want {
			t.Errorf("WorkspaceChoice(%+v) = %q, want %q", c.workspace, got, c.want)
		}
	}
}

// A schedule made with the command line knows only a folder, and still belongs to the project of that folder.
func TestAProjectHasTheSchedulesOfItsFolder(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.Projects.Set([]protocol.Project{{ID: "p1", Path: "/work/atlas"}, {ID: "p2", Path: "/work/borealis"}})
	s.Workspaces.Set([]protocol.Workspace{{ID: "w1", ProjectID: "p1", Cwd: "/work/atlas-fix"}, {ID: "w2", ProjectID: "p2", Cwd: "/work/borealis"}})
	s.Schedules.Set([]protocol.Schedule{
		{ID: "workspace", WorkspaceID: "w1", Cwd: "/work/atlas-fix"},
		{ID: "folder", Cwd: "/work/atlas"},
		{ID: "worktree", Cwd: "/work/atlas-fix"},
		{ID: "elsewhere", Cwd: "/work/notes"},
		{ID: "nowhere"},
	})
	var got []string
	for _, sc := range s.ProjectSchedules("p1") {
		got = append(got, sc.ID)
	}
	if want := []string{"workspace", "folder", "worktree"}; !slices.Equal(got, want) {
		t.Errorf("schedules of p1 = %v, want %v", got, want)
	}
	if got := s.ProjectSchedules("p2"); len(got) != 0 {
		t.Errorf("schedules of p2 = %v, want none", got)
	}
}
