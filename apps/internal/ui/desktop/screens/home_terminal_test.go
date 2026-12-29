//go:build !js

package screens

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOpeningAWaitingTerminalEndsItsWait opens a terminal that waits in another workspace, whose terminals the app has not read yet. The host has to hear of it at once: the user may leave before they are there.
func TestOpeningAWaitingTerminalEndsItsWait(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "here", ProjectID: "kaji", Title: "Here", Cwd: "/kaji"}, {ID: "there", ProjectID: "kaji", Title: "There", Cwd: "/kaji"}})
	}, func(cx *core.Scope, s *state.AppState) core.Node { return HomeScreen(cx, s, false) })
	r.Post(func() { r.State.SelectWorkspace("here") })
	r.Host.Push(protocol.MsgTerminalUpdateEvent, protocol.TerminalInfo{ID: "term", WorkspaceID: "there", Title: "claude", Active: true, Activity: &protocol.TerminalActivity{State: protocol.TerminalActivityIdle, AttentionReason: protocol.TerminalAttentionNeedsInput, ChangedAt: 1}})
	r.WaitFor("id:home-terminal-term", 5*time.Second)
	r.Press("id:home-terminal-term")
	r.WaitUntil(5*time.Second, func() bool {
		asked := r.Host.Got(protocol.MsgTerminalFocusReq)
		return len(asked) > 0 && strings.Contains(string(asked[0]), `"term"`)
	})
}
