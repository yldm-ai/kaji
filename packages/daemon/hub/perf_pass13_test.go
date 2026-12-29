//go:build !js

package hub

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass13LinkManagerElsewhereAndHostStatus(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	lm := NewLinkManager(st, "local", nil)
	defer lm.Close()
	lm.Report("ctrl", []protocol.FleetMember{
		{ServerID: "s1", Name: "Alpha", Online: true, Version: "1.0"},
		{ServerID: "s2", Name: "Beta", Online: false, Version: "1.1"},
		{ServerID: "s3", Name: "Gamma", Online: true, Version: "1.2"},
	})
	known := []protocol.ConnectedHost{{ID: "h2", ServerID: "s2"}}
	elsewhere := lm.Elsewhere(known)
	if len(elsewhere) != 2 || elsewhere[0].ServerID != "s1" || elsewhere[0].Status != LinkOnline || elsewhere[1].ServerID != "s3" {
		t.Fatalf("unexpected Elsewhere = %+v", elsewhere)
	}
	if st := lm.hostStatus(protocol.ConnectedHost{ID: "h1", ServerID: "s1"}); st != LinkOnline {
		t.Fatalf("hostStatus(s1) = %q, want %q", st, LinkOnline)
	}
	if st := lm.hostStatus(protocol.ConnectedHost{ID: "h2", ServerID: "s2", Disabled: true}); st != LinkDisabled {
		t.Fatalf("hostStatus(disabled) = %q, want %q", st, LinkDisabled)
	}
}
