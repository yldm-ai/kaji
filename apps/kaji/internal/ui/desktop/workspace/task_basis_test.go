//go:build !js

package workspace

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBriefIsOfTheSessionShown keeps what a session was told open while another session of the same kind is chosen.
func TestBriefIsOfTheSessionShown(t *testing.T) {
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		conversation := workspace.NewSessionConversation(cx, app, app.SelectedSessionID.Get, chat.NewConversationState(cx))
		return core.View{Style: core.Style{Height: core.Pt(600)}, Children: []core.Node{
			conversation.Viewport(cx, "conversation", 600, func(*core.Scope) core.Node { return nil }, func() bool { return false }),
		}}
	})
	host.answer(protocol.MsgSessionBriefReq, func(req json.RawMessage) any {
		if strings.Contains(string(req), `"a"`) {
			return protocol.SessionBrief{Instructions: "Fix the login"}
		}
		return protocol.SessionBrief{Instructions: "Write the notes"}
	})
	s.state.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
		info.Features.SessionBrief = true
		return info
	})
	s.state.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "a", WorkspaceID: "w", ParentSessionID: "lead", Status: protocol.SessionStatusIdle},
		{ID: "b", WorkspaceID: "w", ParentSessionID: "lead", Status: protocol.SessionStatusIdle},
	})
	for _, id := range []string{"a", "b"} {
		s.state.TimelineSignal(id).Set([]protocol.TimelineRow{{SessionID: id, Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Ready."}}})
		s.state.TimelineView(id).Loaded.Set(true)
	}
	s.state.SelectedSessionID.Set("a")
	s.Settle()
	s.Press("id:task-basis")
	s.WaitFor("text:Fix the login", 3*time.Second)
	s.state.SelectedSessionID.Set("b")
	s.Settle()
	s.WaitUntil(3*time.Second, func() bool { return s.Exists("text:Write the notes") })
	if s.Exists("text:Fix the login") {
		t.Error("what the first session was told is shown for the second")
	}
}
