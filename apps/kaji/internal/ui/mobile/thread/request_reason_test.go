//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneMessageDoesNotDenyARequest has a request come while the user writes, whose Send then sends the message, and has them write the next text with the request in view, which denies it.
func TestPhoneMessageDoesNotDenyARequest(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	session := protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", Provider: "claude", Status: protocol.SessionStatusRunning, Sequence: 100}
	host.answer(protocol.MsgSendSessionMsgReq, session)
	host.answer(protocol.MsgPermissionRespReq, session)
	s.Type("id:session-composer-input", "fix the te")
	session.Sequence++
	session.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p", SessionID: "a", ToolName: "Bash", Command: "rm -rf build", CreatedAt: time.Now()}}
	host.answer(protocol.MsgSendSessionMsgReq, session)
	s.state.Sessions.Set([]protocol.SessionSnapshot{session})
	s.Settle()
	s.Advance(5 * time.Second)
	s.Type("id:session-composer-input", "sts")
	s.Press("id:composer-send")
	s.WaitUntil(5*time.Second, func() bool {
		return host.count(protocol.MsgSendSessionMsgReq)+host.count(protocol.MsgPermissionRespReq) > 0
	})
	if n := host.count(protocol.MsgPermissionRespReq); n != 0 {
		t.Fatal("the message denied the request that came while it was written")
	}

	session.Sequence++
	s.state.Sessions.Set([]protocol.SessionSnapshot{session})
	s.Settle()
	s.Advance(2 * time.Second)
	s.Type("id:session-composer-input", "use make clean")
	s.Press("id:composer-send")
	s.WaitUntil(5*time.Second, func() bool { return host.count(protocol.MsgPermissionRespReq) == 1 })
	var said protocol.PermissionResponseRequest
	host.last(t, protocol.MsgPermissionRespReq, &said)
	if said.Decision != protocol.PermissionDeny || said.Message != "use make clean" {
		t.Fatalf("answered %+v", said)
	}
}
