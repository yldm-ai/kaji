//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPlacementOutlastsAFailedAnswer keeps what the daemon said of the hosts for new work when it fails to answer once, and not on the next computer.
func TestPlacementOutlastsAFailedAnswer(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgPlacementStatusReq, protocol.PlacementStatus{Hosts: []protocol.PlacementHost{{ServerID: "build"}}, Control: &protocol.PlacementControl{ServerID: "build"}})
	n := s.Nodes
	ask := func() {
		t.Helper()
		asked := d.times(protocol.MsgPlacementStatusReq)
		app.Post(func() {
			s.ConnStatus.Set("connected")
			s.ServerInfo.Set(protocol.ServerInfoPayload{Features: protocol.ServerFeatures{Placement: true}})
			n.refreshPlacement()
		})
		app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgPlacementStatusReq) > asked && !n.inFlight[placementAsk] })
	}
	ask()
	if n.control.GetUntracked() != "build" || len(n.placement.GetUntracked()) != 1 {
		t.Fatalf("control %q, placement %v", n.control.GetUntracked(), n.placement.GetUntracked())
	}
	d.fail("busy", protocol.MsgPlacementStatusReq)
	ask()
	if n.control.GetUntracked() != "build" || len(n.placement.GetUntracked()) != 1 {
		t.Errorf("one failed answer leaves control %q and placement %v", n.control.GetUntracked(), n.placement.GetUntracked())
	}
	app.Post(func() { s.ActiveHostID.Set("other") })
	app.Settle()
	ask()
	if n.control.GetUntracked() != "" || n.placement.GetUntracked() != nil {
		t.Errorf("the next computer has control %q and placement %v of the one before", n.control.GetUntracked(), n.placement.GetUntracked())
	}
}
