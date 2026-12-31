package modals

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestARefusedProfileLeavesTheMode picks a profile whose agent the computer does not have. The palette then sent the profile's mode once more by itself, and the session of the other agent took it.
func TestARefusedProfileLeavesTheMode(t *testing.T) {
	spaces := []protocol.Workspace{{ID: "w", ProjectID: "kaji", Title: "Login"}}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgProfileListReq, []protocol.SessionProfile{{ID: "p", Name: "Fixer", Provider: "claude", Mode: "bypassPermissions"}})
		h.Always(protocol.MsgFetchWorkspacesReq, spaces)
		h.Always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}}, Workspaces: spaces, Sessions: []protocol.SessionSnapshot{{ID: "s", WorkspaceID: "w", Provider: "demo", Mode: "default", Sequence: 1}}})
		h.Answer(protocol.MsgUpdateSessionReq, func(raw json.RawMessage) (any, string) {
			var req protocol.UpdateSessionRequest
			_ = json.Unmarshal(raw, &req)
			if req.Provider != "" {
				return nil, "unknown provider"
			}
			return protocol.SessionSnapshot{ID: req.SessionID, Provider: "demo", Mode: req.Mode, Sequence: 2}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return commandCenter(cx, s, func(string) bool { return false })
	})
	r.WaitUntil(5*time.Second, func() bool {
		return len(r.State.Sessions.GetUntracked()) == 1 && len(r.State.Profiles.GetUntracked()) == 1
	})
	r.Post(func() {
		r.State.ActiveNav.Set(state.NavWorkspace)
		r.State.SelectedWorkspaceID.Set("w")
		r.State.SelectedSessionID.Set("s")
		r.State.CommandOpen.Set(true)
	})
	r.Type("id:command-center-palette >> role:textbox", "Fixer")
	r.WaitFor("id:command-center-palette >> role:option >> text:/Fixer/", 5*time.Second)
	r.Press("id:command-center-palette >> role:option >> nth=0")
	r.WaitFor("text:The session was not changed: unknown provider", 5*time.Second)
	if asked := r.Host.Got(protocol.MsgUpdateSessionReq); len(asked) != 1 {
		t.Errorf("the palette sent %d changes for one profile: %s", len(asked), asked)
	}
	if got := r.State.SelectedSession().Mode; got != "default" {
		t.Errorf("the refused profile left the session in the mode %q", got)
	}
}
