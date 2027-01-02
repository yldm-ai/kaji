//go:build !js

package server

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A computer with a link to the control computer that leads only one way gets a board without its own tasks, which says so.
func TestABoardNamesTheComputerThatTheControlComputerDoesNotKnow(t *testing.T) {
	start := func() *fleetDaemon {
		f := &fleetDaemon{home: t.TempDir()}
		d, err := Start(Options{HomeDir: f.home, ListenAddr: "127.0.0.1:0", Fleet: &FleetOptions{
			SelfAddresses: func(protocol.ConnectedHost) []string { return nil },
			ShareAddress:  func(protocol.ConnectedHost) string { return "" },
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		f.Daemon = d
		f.cl = dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
		return f
	}
	control, worker := start(), start()
	worker.add(t, "Control", control)
	if _, err := control.cl.ControlPromote(t.Context()); err != nil {
		t.Fatal(err)
	}
	unread := func(hosts []protocol.TaskHost) bool {
		return len(hosts) == 2 && hosts[0].ServerID == control.ServerID() && hosts[1].ServerID == worker.ServerID() && hosts[1].Online && hosts[1].Error != ""
	}
	waitFor(t, 20*time.Second, "the board and the list to name the computer that asks", func() bool {
		board, err := worker.cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{})
		if err != nil || !unread(board.Hosts) {
			return false
		}
		list, err := worker.cl.ListTasks(t.Context(), protocol.TaskListRequest{})
		return err == nil && unread(list.Hosts)
	})
}
