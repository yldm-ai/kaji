//go:build !js

package sidebar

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

// TestOverviewIsOnTheHostsClock has a session that has worked for five minutes on hosts whose clocks are off.
func TestOverviewIsOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
				s.UseWorkbench()
				return core.View{Style: core.Style{Width: core.Pt(310), Height: core.Pt(800)}, Children: []core.Node{dragdrop.Area{Children: []core.Node{View{App: s}}}}}
			}, fakehost.RealTime())
			r.SetClock(ahead)
			began := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			r.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "busy", Title: "Fix the build", Sequence: 1, Status: protocol.SessionStatusRunning, TurnStartedAt: &began, UpdatedAt: began})
			r.WaitFor("id:overview-running-busy", 5*time.Second)
			if !r.Exists(`id:overview-running-busy >> text:"5m"`) {
				t.Errorf("the row does not say five minutes: %q", r.Find("id:overview-running-busy >> text:/[0-9]+m/").Text)
			}
		})
	}
}

// TestListsAreOnTheHostsClock has a session that ended five minutes ago on hosts whose clocks are off, in the list of workspaces and among the recent sessions above it.
func TestListsAreOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			ended := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			spaces := []protocol.Workspace{{ID: "w", ProjectID: "kaji", Title: "Login", UpdatedAt: ended}}
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgFetchWorkspacesReq, spaces)
				h.Always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}},
					Workspaces: spaces, Sessions: []protocol.SessionSnapshot{{ID: "done", WorkspaceID: "w", Title: "Fix the login", Sequence: 1, Status: protocol.SessionStatusIdle, UpdatedAt: ended}, {ID: "also", WorkspaceID: "w", Title: "Review the login", Sequence: 1, Status: protocol.SessionStatusIdle, UpdatedAt: ended}}})
			}, func(cx *core.Scope, s *state.AppState) core.Node {
				s.UseWorkbench()
				return core.View{Style: core.Style{Width: core.Pt(310), Height: core.Pt(800)}, Children: []core.Node{dragdrop.Area{Children: []core.Node{View{App: s}}}}}
			}, fakehost.RealTime(), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
			r.SetClock(ahead)
			r.WaitFor("id:ws-state-w", 5*time.Second)
			r.WaitFor("id:sidebar-quick-also", 5*time.Second)
			if got := r.Find("id:ws-state-w").Text; got != "5m" {
				t.Errorf("the workspace says %q", got)
			}
			// The other one stands beside the recent session.
			if n := len(r.Query("text:/^5m$/")); n != 2 {
				t.Errorf("%d rows say five minutes, want 2", n)
			}
		})
	}
}

// TestARecentSessionIsNeverSecondsOld has a session that just ended: the clock moves by minutes, so seconds would stand still.
func TestARecentSessionIsNeverSecondsOld(t *testing.T) {
	ended := time.Now()
	spaces := []protocol.Workspace{{ID: "w", ProjectID: "kaji", Title: "Login", UpdatedAt: ended}}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, spaces)
		h.Always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}},
			Workspaces: spaces, Sessions: []protocol.SessionSnapshot{{ID: "done", WorkspaceID: "w", Title: "Fix the login", Sequence: 1, Status: protocol.SessionStatusIdle, UpdatedAt: ended}, {ID: "also", WorkspaceID: "w", Title: "Review the login", Sequence: 1, Status: protocol.SessionStatusIdle, UpdatedAt: ended}}})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.UseWorkbench()
		return core.View{Style: core.Style{Width: core.Pt(310), Height: core.Pt(800)}, Children: []core.Node{dragdrop.Area{Children: []core.Node{View{App: s}}}}}
	}, fakehost.RealTime(), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	r.WaitFor("id:sidebar-quick-also", 5*time.Second)
	if n := len(r.Query("text:/^[0-9]+s$/")); n != 0 {
		t.Errorf("%d rows count seconds", n)
	}
	if !r.Exists("text:/^1m$/") {
		t.Error("the recent session does not say one minute")
	}
}
