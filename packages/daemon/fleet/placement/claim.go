//go:build !js

package placement

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Claim is the place of one piece of work on the host that it is asking for room. Until the host has answered, no reading of it shows that work, and other work that is placed at the same moment would choose the same host. It only changes the order: whether the host has room is for the host to say.
//
// A Claim belongs to one goroutine and is on one host at most.
type Claim struct {
	p    *Placer
	host *string
}

// NewClaim returns a claim that is on no host yet.
func (p *Placer) NewClaim() *Claim { return &Claim{p: p} }

// Order is Placer.Order, and in the same step it claims the host that work of tier would ask first of those that may allows. Whoever orders the hosts next sees it, also while a model still looks at the order. may is called with the placer locked.
func (c *Claim) Order(ctx context.Context, rules protocol.HostRules, tier TaskTier, may func(Host) bool) []Candidate {
	c.Release()
	now := c.p.lockFresh(ctx)
	defer c.p.mu.Unlock()
	order := c.p.orderLocked(now, rules)
	suited := slices.Clone(order)
	OrderFor(cmp.Or(tier, TaskTierStandard), suited)
	for _, h := range suited {
		if may(h.Host) {
			c.moveLocked(h.ID)
			break
		}
	}
	return order
}

// Settle claims the first host of order. fresh says that it was chosen from the loads in order, and not at an earlier look. When it was not, or when other work took room there since, and hosts of the same kind are less loaded by now, the best of those comes first instead and instead is true: a choice that was right for one piece of work is not right for all that came at the same moment or wait for the same host. Hosts of another kind stay where they are, as what the work needs may have put them there.
func (c *Claim) Settle(order []Candidate, tier TaskTier, fresh bool) (settled []Candidate, instead bool) {
	if len(order) == 0 {
		c.Release()
		return order, false
	}
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.releaseLocked()
	now := func(h Candidate) Candidate {
		if r := c.p.readings[h.ID]; r != nil && r.known {
			h.Load = withClaims(r.load, c.p.claims[h.ID])
		}
		return h
	}
	first, best := now(order[0]), 0
	if !fresh || first.Load.Running+first.Load.Reserved > order[0].Load.Running+order[0].Load.Reserved {
		least := first
		for i, h := range order[1:] {
			h = now(h)
			if !sameKind(&first, &h, tier) {
				continue
			}
			if by, _ := Compare(&h.Load, &least.Load); by < 0 {
				least, best = h, i+1
			}
		}
		if best > 0 {
			order = slices.Insert(slices.Delete(slices.Clone(order), best, best+1), 0, least)
		}
	}
	c.moveLocked(order[0].ID)
	return order, best > 0
}

// sameKind reports whether nothing but their load tells two hosts apart for work of tier.
func sameKind(a, b *Candidate, tier TaskTier) bool {
	if a.Cloud != b.Cloud || a.Overflow != b.Overflow || FitOf(tier, &a.Load) != FitOf(tier, &b.Load) {
		return false
	}
	labels := func(l *protocol.HostLoad) map[string]string {
		out := maps.Clone(l.Caps.Labels)
		delete(out, protocol.HostLabelHost)
		return out
	}
	return maps.Equal(labels(&a.Load), labels(&b.Load))
}

// Move takes the claim to the host that is asked next.
func (c *Claim) Move(id string) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.moveLocked(id)
}

// Reserved ends the claim, as load, the answer of its host, counts the work from now on.
func (c *Claim) Reserved(load protocol.HostLoad) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	if c.host != nil {
		c.p.noteLocked(*c.host, load)
	}
	c.releaseLocked()
}

// Release ends the claim. It does nothing for one that is on no host.
func (c *Claim) Release() {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.releaseLocked()
}

func (c *Claim) moveLocked(id string) {
	if c.host != nil && *c.host == id {
		return
	}
	c.releaseLocked()
	c.host = &id
	c.p.claims[id]++
}

func (c *Claim) releaseLocked() {
	if c.host == nil {
		return
	}
	if c.p.claims[*c.host]--; c.p.claims[*c.host] <= 0 {
		delete(c.p.claims, *c.host)
	}
	c.host = nil
}

// withClaims is load with n more reservations, as Gauge.Reserve counts them.
func withClaims(load protocol.HostLoad, n int) protocol.HostLoad {
	if n == 0 {
		return load
	}
	load.Reserved += n
	if load.Slots != nil {
		load.Slots = new(max(*load.Slots-n, 0))
	}
	if load.Caps.MaxSessions > 0 {
		load.Score = max(load.Score, float64(load.Running+load.Reserved+load.Queued)/float64(load.Caps.MaxSessions))
	}
	return load
}
