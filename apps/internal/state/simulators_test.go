//go:build !js && !ios && !android

package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSimulatorShowsAfterANewConnection starts a simulator from a list that was read before the app connected again: it shows once it runs.
func TestSimulatorShowsAfterANewConnection(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	sims := s.RemoteDesktop.Simulators
	sim := protocol.RemoteSimulator{ID: "phone", Name: "Phone", State: protocol.RemoteSimulatorOff}
	app.Post(func() {
		s.RemoteDesktop.Open.Set(true)
		sims.List.Set([]protocol.RemoteSimulator{sim})
		sims.Open(sim)
	})
	app.Settle()
	sim.State, sim.DisplayID = protocol.RemoteSimulatorOn, 7
	app.Post(func() { sims.apply([]protocol.RemoteSimulator{sim}) })
	app.Settle()
	if got := s.RemoteDesktop.DisplayID.GetUntracked(); got != 7 {
		t.Errorf("display %d shows once the simulator runs, want its own", got)
	}
}
