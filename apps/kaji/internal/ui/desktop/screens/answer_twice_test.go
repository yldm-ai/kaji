//go:build !js

package screens

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestADoubleClickAnswersOneRequest presses twice in a row where the next request takes the place of the answered one: in the slot above the message box, on a row of Home and on the row below it.
func TestADoubleClickAnswersOneRequest(t *testing.T) {
	ask := func(id string) protocol.SessionPermissionRequest {
		return protocol.SessionPermissionRequest{ID: id, ToolName: "Bash", Command: "go test ./" + id}
	}
	home := func(cx *core.Scope, s *state.AppState) core.Node { return HomeScreen(cx, s, false) }
	for name, c := range map[string]struct {
		page          func(*core.Scope, *state.AppState) core.Node
		waiting       map[string][]protocol.SessionPermissionRequest
		first, second string
	}{
		"slot":     {deskworkspace.AttentionSlot, map[string][]protocol.SessionPermissionRequest{"a": {ask("p1"), ask("p2")}}, "perm-allow-once", "perm-allow-once"},
		"home row": {home, map[string][]protocol.SessionPermissionRequest{"a": {ask("p1"), ask("p2")}}, "home-approve-a", "home-approve-a"},
		"next row": {home, map[string][]protocol.SessionPermissionRequest{"a": {ask("p1")}, "b": {ask("p2")}}, "home-approve-a", "home-approve-b"},
	} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgPermissionRespReq, struct{}{}) }, c.page)
			at := time.Now()
			var sessions []protocol.SessionSnapshot
			var workspaces []protocol.Workspace
			for i, id := range []string{"a", "b"} {
				if asks := c.waiting[id]; asks != nil {
					workspaces = append(workspaces, protocol.Workspace{ID: id, ProjectID: "kaji", Title: id, Cwd: "/kaji/" + id})
					sessions = append(sessions, protocol.SessionSnapshot{ID: "s" + id, WorkspaceID: id, Status: protocol.SessionStatusRunning, PendingPermissions: asks, UpdatedAt: at.Add(-time.Duration(i) * time.Minute)})
				}
			}
			r.State.Workspaces.Set(workspaces)
			r.State.Sessions.Set(sessions)
			r.State.SelectedWorkspaceID.Set("a")
			r.WaitFor("id:"+c.first, 5*time.Second)
			answered := func() (ids []string) {
				for _, raw := range r.Host.Got(protocol.MsgPermissionRespReq) {
					var req protocol.PermissionResponseRequest
					if err := json.Unmarshal(raw, &req); err != nil {
						t.Fatal(err)
					}
					ids = append(ids, req.PermissionID)
				}
				return ids
			}

			r.Press("id:" + c.first)
			r.Settle()
			if got := answered(); len(got) != 0 {
				t.Fatalf("a press on a request that just came answered %v", got)
			}
			r.Advance(state.CardGuard)
			r.Press("id:" + c.first)
			r.WaitFor("id:"+c.second, 5*time.Second)
			r.Press("id:" + c.second)
			r.WaitUntil(5*time.Second, func() bool { return len(answered()) > 0 })
			r.Settle()
			if got := answered(); len(got) != 1 || got[0] != "p1" {
				t.Fatalf("a double click answered %v, want p1 alone", got)
			}
			r.Advance(state.CardGuard)
			r.Press("id:" + c.second)
			r.WaitUntil(5*time.Second, func() bool { return len(answered()) == 2 })
			if got := answered(); got[1] != "p2" {
				t.Fatalf("then answered %v", got)
			}
		})
	}
}
