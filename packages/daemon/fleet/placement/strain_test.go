//go:build !js

package placement

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func host(id, reason string, running int, load1 float64) protocol.PlacementHost {
	return protocol.PlacementHost{ID: id, Reason: reason, Load: &protocol.HostLoad{Cores: 4, Running: running, Load1: &load1, Reason: reason}}
}

func TestOverloaded(t *testing.T) {
	kept := host("k", protocol.PlacementCPU, 3, 9)
	kept.Load.Caps.KeepSessions = true
	for name, tc := range map[string]struct {
		h    protocol.PlacementHost
		want bool
	}{
		"cpu":             {host("a", protocol.PlacementCPU, 1, 1), true},
		"memory":          {host("a", protocol.PlacementMemory, 1, 1), true},
		"stale load":      {host("a", protocol.PlacementNoSlot, 1, 8), false},
		"full":            {host("a", protocol.PlacementSessions, 4, 3), false},
		"nothing to give": {host("a", protocol.PlacementCPU, 0, 9), false},
		"disk":            {host("a", protocol.PlacementDisk, 2, 9), false},
		"cordoned":        {host("a", protocol.PlacementOff, 2, 9), false},
		"offline":         {protocol.PlacementHost{ID: "a", Reason: protocol.PlacementOffline}, false},
		"keeps sessions":  {kept, false},
	} {
		if got := Overloaded(&tc.h); got != tc.want {
			t.Errorf("%s: overloaded = %v", name, got)
		}
	}
}

func TestStrainHasToLast(t *testing.T) {
	var s Strain
	start := time.Now()
	busy := func(ids ...string) (out []protocol.PlacementHost) {
		for _, id := range ids {
			out = append(out, host(id, protocol.PlacementCPU, 2, 1))
		}
		return out
	}
	at := func(min int, hosts []protocol.PlacementHost) string {
		got := ""
		for _, h := range s.Observe(hosts, start.Add(time.Duration(min)*time.Minute), 3*time.Minute) {
			got += h.ID
		}
		return got
	}
	for _, step := range []struct {
		min   int
		hosts []protocol.PlacementHost
		want  string
	}{
		{0, busy("b"), ""}, {1, busy("a", "b"), ""}, {3, busy("a", "b"), "b"}, {4, busy("a", "b"), "ba"},
		// A pause starts the count anew.
		{5, busy("a"), "a"}, {6, busy("a", "b"), "a"}, {8, busy("a", "b"), "a"}, {9, busy("a", "b"), "ab"},
	} {
		if got := at(step.min, step.hosts); got != step.want {
			t.Fatalf("minute %d: %q, want %q", step.min, got, step.want)
		}
	}
	s.Leave("a", start.Add(15*time.Minute))
	if got := at(14, busy("a", "b")); got != "b" {
		t.Errorf("a host that was just relieved: %q", got)
	}
	if got := at(15, busy("a", "b")); got != "ab" {
		t.Errorf("after the pause: %q", got)
	}
}

// Sessions that just started are not in the readings yet, so each takes its share of the free cores, memory and disk.
func TestStartingSessionsTakeTheirShare(t *testing.T) {
	cpu, mem, disk := 10.0, 10.0, uint64(500<<30)
	r := Reading{Cores: 8, CPUPercent: &cpu, MemoryTotal: 64 << 30, MemoryPercent: &mem, DiskFree: &disk}
	slots := func(running, starting int) int {
		r.Running, r.Starting = running, starting
		return *NewGauge().Load(r, protocol.PlacementConfig{MaxSessions: 20}).Slots
	}
	if settled, burst := slots(4, 0), slots(4, 4); settled != 5 || burst != 1 {
		t.Errorf("%d slots beside settled sessions and %d beside new ones, want 5 and 1", settled, burst)
	}
}
