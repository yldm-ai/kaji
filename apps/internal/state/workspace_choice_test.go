package state

import (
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
