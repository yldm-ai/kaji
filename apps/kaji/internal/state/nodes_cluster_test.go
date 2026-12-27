package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A question the user has not answered goes away with what it is about.
func TestClusterActionApplies(t *testing.T) {
	st := protocol.DaemonVersions{Previous: "0.1.1.4"}
	for _, tc := range []struct {
		name string
		st   protocol.DaemonVersions
		req  protocol.DaemonVersionAction
		want bool
	}{
		{"roll back", st, protocol.DaemonVersionAction{Action: protocol.DaemonRollBack}, true},
		{"roll back to nothing", protocol.DaemonVersions{}, protocol.DaemonVersionAction{Action: protocol.DaemonRollBack}, false},
		{"update", st, protocol.DaemonVersionAction{Action: protocol.DaemonUpdate}, true},
		{"update a daemon that the app replaces", protocol.DaemonVersions{Managed: true}, protocol.DaemonVersionAction{Action: protocol.DaemonUpdate}, false},
	} {
		if got := clusterActionApplies(tc.st, tc.req); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
