//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAProposedMoveTellsComputersApart has a session ask to move to one of two computers of the same name.
func TestAProposedMoveTellsComputersApart(t *testing.T) {
	session := protocol.SessionSnapshot{ID: "a", Provider: "demo", Status: protocol.SessionStatusIdle, MoveProposal: &protocol.SessionMoveProposal{HostID: "b", HostName: "studio", Mode: protocol.SessionMoveModeMove, Reason: "It has the simulator."}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, InitialAppearance: "light"})
		st.Sessions.Set([]protocol.SessionSnapshot{session})
		st.HubHosts.Set([]protocol.ConnectedHost{{ID: "b", Name: "studio", URL: "http://10.0.0.2:6767", ServerID: "server-b", Status: "online"}, {ID: "c", Name: "studio", URL: "http://10.0.0.3:6767", ServerID: "server-c", Status: "online"}})
		return core.View{Style: core.Style{Padding: core.All(16)}, Children: []core.Node{slotCardBody(cx, st, state.SlotCard{Kind: state.SlotMoveProposal, Session: session}, func() bool { return true })}}
	}, nsgotest.Size(720, 140), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.WaitFor("id:session-move-proposal", 3*time.Second)
	app.Settle()
	app.Screenshot("one-name/desktop-proposal")
	if !app.Exists("id:session-move-proposal >> text:/10.0.0.2:6767/") {
		t.Errorf("two computers of one name look the same: %q", app.Texts())
	}
}
