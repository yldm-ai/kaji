//go:build !js

package daemoncmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFindNode(t *testing.T) {
	hosts := []protocol.PlacementHost{{ServerID: "kaji-1", Name: "box"}, {ID: "host-2", ServerID: "kaji-2", Name: "pve.lan"}, {ID: "host-3", ServerID: "kaji-3", Name: "box"}}
	saved := []protocol.ConnectedHost{{ID: "host-2", Name: "Server"}, {ID: "host-3", Name: "gpu"}}
	for ref, want := range map[string]string{"kaji-1": "kaji-1", "host-2": "kaji-2", "server": "kaji-2", "PVE.lan": "kaji-2", "gpu": "kaji-3"} {
		if h, err := findNode(hosts, saved, ref); err != nil || h.ServerID != want {
			t.Errorf("%s: %+v, %v; want %s", ref, h, err, want)
		}
	}
	for ref, want := range map[string]string{"box": "2 hosts are called", "nas": "there are box, Server, gpu"} {
		if h, err := findNode(hosts, saved, ref); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %+v, %v; want %q", ref, h, err, want)
		}
	}
}

func TestMoveTargets(t *testing.T) {
	host := func(id, reason string, score float64) protocol.PlacementHost {
		return protocol.PlacementHost{ServerID: id, Reason: reason, Load: &protocol.HostLoad{Score: score}}
	}
	got := ""
	for _, h := range moveTargets([]protocol.PlacementHost{host("drained", "", 0), host("busy", protocol.PlacementNoSlot, .9), host("idle", "", .1), host("control", protocol.PlacementControlOnly, 0), host("cordoned", protocol.PlacementOff, 0), host("tainted", protocol.PlacementTaint, 0), host("full", protocol.PlacementDisk, 0), {ServerID: "new"}}, "drained") {
		got += h.ServerID + " "
	}
	if got != "idle busy " {
		t.Errorf("targets %q, want the idle host before the busy one and no other", got)
	}
}
