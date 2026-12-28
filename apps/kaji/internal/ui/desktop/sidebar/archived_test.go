//go:build !js

package sidebar

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestArchivedSwitchWhereItApplies offers the switch between archived and other workspaces in every grouping that follows it, and hides the other hosts only there.
func TestArchivedSwitchWhereItApplies(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "now", Title: "Current"}, {ID: "old", Title: "Finished", Archived: true}})
		s.RemoteWorkspaces.Set([]state.HostWorkspace{{HostID: "h", HostName: "Workstation", Workspace: protocol.Workspace{ID: "far", Title: "Elsewhere"}}})
		return core.View{Children: []core.Node{
			listOptions(cx, s, core.NewSignal(cx, false)),
			otherHostWorkspaces(cx, s, nil),
		}}
	}, nsgotest.Size(300, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}))
	for _, tc := range []struct {
		grouping string
		applies  bool
	}{{state.SidebarGroupProject, true}, {state.SidebarGroupTimeline, true}, {state.SidebarGroupStatus, false}} {
		app.Post(func() {
			if err := s.Shell.SidebarGrouping.Set(tc.grouping); err != nil {
				t.Error(err)
			}
			s.ShowArchived.Set(true)
		})
		app.Settle()
		if got := app.Exists("id:sidebar-other-hosts"); got == tc.applies {
			t.Errorf("grouped by %s with the archived workspaces chosen, the other hosts show: %t", tc.grouping, got)
		}
		app.Press("id:sidebar-options")
		app.Settle()
		if got := app.Exists("id:sidebar-show-archived"); got != tc.applies {
			t.Errorf("grouped by %s the menu offers the archived workspaces: %t, want %t", tc.grouping, got, tc.applies)
		}
		app.Key("escape")
		app.Settle()
	}
}
