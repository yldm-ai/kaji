package placement

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClaimsSpreadWorkThatComesAtOnce(t *testing.T) {
	idle := protocol.HostLoad{Accepting: true, Slots: new(2), Caps: protocol.PlacementConfig{MaxSessions: 4}}
	src := &fakeSource{hosts: []Host{{Online: true}, {ID: "b", Online: true}, {ID: "c", Online: true}}, loads: map[string]protocol.HostLoad{"": idle, "b": idle, "c": idle}}
	p := NewPlacer(src)
	all := func(Host) bool { return true }
	first := func(may func(Host) bool) (*Claim, string) {
		c := p.NewClaim()
		order := c.Order(t.Context(), protocol.HostRules{}, TaskTierStandard, may)
		for _, h := range order {
			if may(h.Host) {
				return c, h.ID
			}
		}
		t.Fatal("no host")
		return nil, ""
	}

	// No host has answered yet, and each piece of work sees those before it.
	got := map[string]int{}
	var claims []*Claim
	for range 6 {
		c, id := first(all)
		claims = append(claims, c)
		got[id]++
	}
	if got[""] != 2 || got["b"] != 2 || got["c"] != 2 {
		t.Errorf("6 tasks at once went to %v, want 2 each", got)
	}
	// Claims only order the hosts. Whether one is full is for the host to say.
	if order := p.Order(t.Context(), protocol.HostRules{}); len(order) != 3 || *order[0].Load.Slots != 0 {
		t.Errorf("with all slots claimed the order is %+v", order)
	}
	for _, c := range claims {
		c.Release()
		c.Release()
	}
	if len(p.claims) != 0 {
		t.Errorf("claims are left: %v", p.claims)
	}

	// Work that cannot go to the first host claims the one it will ask.
	if _, id := first(func(h Host) bool { return h.ID == "c" }); id != "c" || p.claims["c"] != 1 || len(p.claims) != 1 {
		t.Errorf("work for c claims %v", p.claims)
	}
	// A refusal moves the claim, and an answer with a reservation takes its place.
	c, _ := first(all)
	c.Move("b")
	reserved := idle
	reserved.Reserved, reserved.Slots = 1, new(1)
	c.Reserved(reserved)
	if p.claims["b"] != 0 || p.readings["b"].load.Reserved != 1 {
		t.Errorf("after the reservation: claims %v, load %+v", p.claims, p.readings["b"].load)
	}
}

func TestSettleSpreadsOneAnswerOverEqualHosts(t *testing.T) {
	idle := protocol.HostLoad{Accepting: true, Slots: new(4), Caps: protocol.PlacementConfig{MaxSessions: 4}}
	gpu := idle
	gpu.Caps.Labels = map[string]string{"gpu": "yes"}
	src := &fakeSource{hosts: []Host{{Online: true}, {ID: "b", Online: true}, {ID: "c", Online: true}, {ID: "gpu", Online: true}, {ID: "node", Online: true, Cloud: true}}, loads: map[string]protocol.HostLoad{"": idle, "b": idle, "c": idle, "gpu": gpu, "node": idle}}
	settle := func(t *testing.T, first string) map[string]int {
		p := NewPlacer(src)
		// Every piece of work has the same answer, made from the loads before any of them went anywhere.
		order := p.Order(t.Context(), protocol.HostRules{})
		i := slices.IndexFunc(order, func(c Candidate) bool { return c.ID == first })
		order[0], order[i] = order[i], order[0]
		got := map[string]int{}
		for range 6 {
			settled, instead := p.NewClaim().Settle(order, TaskTierStandard, true)
			if instead != (settled[0].ID != first) || len(settled) != len(order) {
				t.Errorf("settled on %q of %d hosts, instead is %t", settled[0].ID, len(settled), instead)
			}
			got[settled[0].ID]++
		}
		return got
	}
	if got := settle(t, "b"); got[""] != 2 || got["b"] != 2 || got["c"] != 2 {
		t.Errorf("6 tasks for b went to %v, want 2 on each of its kind", got)
	}
	// What the work needs may be why it goes to the only host of a kind.
	for _, only := range []string{"gpu", "node"} {
		if got := settle(t, only); got[only] != 6 {
			t.Errorf("6 tasks for %s went to %v", only, got)
		}
	}
	// An answer from an earlier look knows nothing of what its host does by now, even when this look does.
	p := NewPlacer(src)
	p.NewClaim().Move("b")
	p.Order(t.Context(), protocol.HostRules{})
	p.NewClaim().Move("b")
	order := p.Order(t.Context(), protocol.HostRules{})
	i := slices.IndexFunc(order, func(c Candidate) bool { return c.ID == "b" })
	order[0], order[i] = order[i], order[0]
	if settled, instead := p.NewClaim().Settle(order, TaskTierStandard, true); instead || settled[0].ID != "b" {
		t.Errorf("a choice that saw the load of b went to %q", settled[0].ID)
	}
	if settled, instead := p.NewClaim().Settle(order, TaskTierStandard, false); !instead || settled[0].ID == "b" || settled[0].Cloud {
		t.Errorf("an old choice of b, which is the busiest, went to %q", settled[0].ID)
	}
}

func TestALittleLessLoadDoesNotDrawAllWork(t *testing.T) {
	at := func(cpu float64) protocol.HostLoad {
		return protocol.HostLoad{Accepting: true, Cores: 4, CPUPercent: &cpu, Score: cpu / 80, Slots: new(4), Caps: protocol.PlacementConfig{MaxSessions: 4, MaxCPUPercent: 80, SessionCores: 0.25}}
	}
	src := &fakeSource{hosts: []Host{{Online: true}, {ID: "b", Online: true}, {ID: "c", Online: true}}, loads: map[string]protocol.HostLoad{"": at(49.5), "b": at(48), "c": at(48)}}
	p := NewPlacer(src)
	got := map[string]int{}
	for range 6 {
		order := p.Order(t.Context(), protocol.HostRules{})
		p.NewClaim().Move(order[0].ID)
		got[order[0].ID]++
	}
	if got[""] != 2 || got["b"] != 2 || got["c"] != 2 {
		t.Errorf("6 tasks went to %v, want 2 each", got)
	}
	// Sessions that the readings already show are not counted twice.
	busy, old := at(40), at(44)
	old.Running = 2
	if order, by := Compare(&busy, &old); order >= 0 || by != AdvantageLoad {
		t.Errorf("the less loaded host comes %d by %q", order, by)
	}
	old = at(40)
	old.Running, old.Starting = 1, 1
	if order, by := Compare(&busy, &old); order >= 0 || by != AdvantageLoad {
		t.Errorf("a host where a session just started comes %d by %q", order, by)
	}
}
