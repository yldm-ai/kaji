//go:build !js

package placement

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOverflowHostsComeLast(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "cloud-a", "own", "cloud-b")
	f.hosts[0].Overflow, f.hosts[2].Overflow = true, true
	next := func() (ids []string) {
		t.Helper()
		c.t = c.t.Add(Interval)
		for _, h := range p.Order(t.Context(), anyWork) {
			ids = append(ids, h.ID)
		}
		for _, h := range p.Status(t.Context()).Hosts {
			if h.Next != (h.ID == ids[0]) {
				t.Errorf("status says that next is %v for %s, and the order is %v", h.Next, h.ID, ids)
			}
		}
		return ids
	}
	f.set("cloud-a", 0.1, "")
	f.set("own", 0.7, "")
	f.set("cloud-b", 0.05, "")
	if got := next(); !slices.Equal(got, []string{"own", "cloud-b", "cloud-a"}) {
		t.Errorf("order = %v", got)
	}
	f.set("own", 0.9, protocol.PlacementNoSlot)
	if got := next(); !slices.Equal(got, []string{"cloud-b", "cloud-a"}) {
		t.Errorf("order while the own host is full = %v", got)
	}
}

func TestOverflowAndTiers(t *testing.T) {
	host := func(id string, cores int, overflow, elsewhere bool) Candidate {
		return Candidate{Host: Host{ID: id, Overflow: overflow}, Load: protocol.HostLoad{Cores: cores, Accepting: true, Caps: protocol.PlacementConfig{BuildsElsewhere: elsewhere}}}
	}
	for _, tc := range []struct {
		name  string
		tier  TaskTier
		hosts []Candidate
		want  string
	}{
		{"a cloud node that is large enough goes before an own host that is not", TaskTierHeavy, []Candidate{host("own", 4, false, false), host("cloud", 16, true, false)}, "cloud"},
		{"a host that builds elsewhere is never too small", TaskTierHeavy, []Candidate{host("cloud", 16, true, false), host("own", 4, false, true)}, "own"},
		{"light work does not go to a small cloud node first", TaskTierLight, []Candidate{host("cloud", 2, true, false), host("own", 10, false, false)}, "own"},
	} {
		OrderFor(tc.tier, tc.hosts)
		if got := tc.hosts[0].ID; got != tc.want {
			t.Errorf("%s: %s is first", tc.name, got)
		}
	}
}
