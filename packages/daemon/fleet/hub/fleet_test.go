//go:build !js

package hub

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlComputerReportsItselfOnline(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.MergeFleetMember(protocol.FleetMember{ServerID: "control", JoinedAt: 1, ControlAt: 2}); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(FleetConfig{
		Store:    st,
		Links:    NewLinkManager(st, "control", nil),
		ServerID: "control",
		Name:     "mac-studio",
		Enabled:  func() bool { return true },
	})
	members, _, _, err := f.readMembers()
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 1 || members[0].ServerID != "control" || !members[0].Online {
		t.Fatalf("members = %+v, want the control member online", members)
	}
}
