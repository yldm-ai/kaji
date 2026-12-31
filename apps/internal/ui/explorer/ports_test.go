//go:build !js

package explorer

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPortsAreThoseOfTheWorkspace has the ports of two workspaces read, the first of which answers after the user went to the second.
func TestPortsAreThoseOfTheWorkspace(t *testing.T) {
	late := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgPortsListReq, func(raw json.RawMessage) (any, string) {
			var req protocol.PortsListRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			if req.WorkspaceID == "a" {
				<-late
				return []protocol.ListeningPort{{Port: 3000, PID: 1, Process: "vite"}}, ""
			}
			return []protocol.ListeningPort{{Port: 8080, PID: 2, Process: "server"}}, ""
		})
	}, func(_ *core.Scope, s *state.AppState) core.Node { return View{App: s} })
	r.State.Workspaces.Set([]protocol.Workspace{{ID: "a", Cwd: "/a"}, {ID: "b", Cwd: "/b"}})
	r.State.SelectedWorkspaceID.Set("a")
	r.State.ExplorerTab.Set("ports")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPortsListReq)) > 0 })
	r.State.SelectedWorkspaceID.Set("b")
	r.WaitFor("id:explorer-port-8080", 5*time.Second)
	close(late)
	for range 10 {
		time.Sleep(20 * time.Millisecond)
		r.Settle()
	}
	if !r.Exists("id:explorer-port-8080") || r.Exists("id:explorer-port-3000") {
		t.Error("the workspace shows the ports of the one before")
	}
}
