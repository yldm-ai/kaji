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

// TestADoubleClickAnswersOneRequest presses twice in a row where the next request takes the place of the answered one: in the slot above the message box and on a row of Home.
func TestADoubleClickAnswersOneRequest(t *testing.T) {
	ask := func(id string) protocol.SessionPermissionRequest {
		return protocol.SessionPermissionRequest{ID: id, ToolName: "Bash", Command: "go test ./" + id}
	}
	home := func(cx *core.Scope, s *state.AppState) core.Node { return HomeScreen(cx, s, false) }
	for name, c := range map[string]struct {
		page   func(*core.Scope, *state.AppState) core.Node
		button string
	}{
		"slot": {deskworkspace.AttentionSlot, "id:perm-allow-once"},
		"home": {home, "id:home-approve-a"},
	} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgPermissionRespReq, struct{}{}) }, c.page)
			r.State.Workspaces.Set([]protocol.Workspace{{ID: "a", ProjectID: "kaji", Title: "Checkout", Cwd: "/kaji"}})
			r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "s", WorkspaceID: "a", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{ask("p1"), ask("p2")}, UpdatedAt: time.Now()}})
			r.State.SelectedWorkspaceID.Set("a")
			r.WaitFor(c.button, 5*time.Second)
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

			r.Press(c.button)
			r.Settle()
			if got := answered(); len(got) != 0 {
				t.Fatalf("a press on a request that just came answered %v", got)
			}
			r.Advance(state.CardGuard)
			r.Press(c.button)
			r.WaitFor(c.button, 5*time.Second)
			r.Press(c.button)
			r.WaitUntil(5*time.Second, func() bool { return len(answered()) > 0 })
			r.Settle()
			if got := answered(); len(got) != 1 || got[0] != "p1" {
				t.Fatalf("a double click answered %v, want p1 alone", got)
			}
			r.Advance(state.CardGuard)
			r.Press(c.button)
			r.WaitUntil(5*time.Second, func() bool { return len(answered()) == 2 })
			if got := answered(); got[1] != "p2" {
				t.Fatalf("then answered %v", got)
			}
		})
	}
}
