//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAProposedMoveTellsComputersApart has a session ask to move to one of two computers of the same name.
func TestAProposedMoveTellsComputersApart(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Post(func() {
		s.state.HubHosts.Set([]protocol.ConnectedHost{{ID: "b", Name: "studio", URL: "http://10.0.0.2:6767", ServerID: "server-b", Status: "online"}, {ID: "c", Name: "studio", URL: "http://10.0.0.3:6767", ServerID: "server-c", Status: "online"}})
		list := s.state.Sessions.GetUntracked()
		asking := list[0]
		asking.Sequence++
		asking.MoveProposal = &protocol.SessionMoveProposal{HostID: "b", HostName: "studio", Mode: protocol.SessionMoveModeMove, Reason: "It has the simulator."}
		s.state.Sessions.Set([]protocol.SessionSnapshot{asking})
	})
	s.WaitFor("id:session-move-proposal", 3*time.Second)
	s.Settle()
	s.Screenshot("one-name/phone-proposal")
	if !s.Exists("id:session-move-proposal >> text:/10.0.0.2:6767/") {
		t.Errorf("two computers of one name look the same: %q", s.Texts())
	}
}
