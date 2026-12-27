//go:build !js

package cloud

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	day = 24 * time.Hour
	usd = "USD"
)

// configuredWith returns a provider with cfg in place of its built-in defaults.
func configuredWith(e catalogEntry, cfg map[string]protocol.CloudProviderConfig) (catalogEntry, protocol.CloudProviderConfig) {
	c := cfg[e.ID]
	if c.Region != "" {
		e.Region = c.Region
	}
	if c.InstanceType != "" {
		e.InstanceType = c.InstanceType
	}
	if len(c.AllowedTypes) > 0 {
		e.AllowedTypes = c.AllowedTypes
	}
	return e, c
}

// configured returns a provider with the daemon's configuration in place of its built-in defaults.
func (m *Manager) configured(e catalogEntry) (catalogEntry, protocol.CloudProviderConfig) {
	return configuredWith(e, m.o.Config())
}

// allows checks a machine type against the list of the provider; without a list every type may be created.
func (e catalogEntry) allows(machineType string) error {
	if len(e.AllowedTypes) == 0 || slices.Contains(e.AllowedTypes, protocol.CloudAnyType) || slices.Contains(e.AllowedTypes, machineType) {
		return nil
	}
	return fmt.Errorf("%s is not one of the machine types allowed at %s (%s); change cloud.%s.allowed_types with `kaji daemon config set`", machineType, e.Name, strings.Join(e.AllowedTypes, ", "), e.ID)
}

// priced reports whether a node counts against a budget. Prices in another currency do not, because no exchange rate is known here.
func priced(p protocol.CloudPrice) bool { return p.Known && p.Currency == usd }

// nodeHourly is what a running node costs per hour. What a disk and an address cost is known for the clouds only that the pool works with.
func nodeHourly(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) float64 {
	hourly := 0.0
	if priced(price) {
		hourly = price.Hourly
	}
	return hourly + diskHourly(pool, spec) + pool.Cloud(spec.Provider).AddressHourUSD
}

// diskHourly is what a node costs per hour while its machine is stopped.
func diskHourly(pool protocol.CloudPool, spec protocol.CloudNodeSpec) float64 {
	return pool.Cloud(spec.Provider).DiskHourly(spec.DiskGB)
}

// rate is what a node costs per hour now.
func rate(pool protocol.CloudPool, rec store.CloudNodeRecord) float64 {
	switch {
	case rec.RequestedAt.IsZero(), rec.Node.Phase == protocol.CloudNodeFailed:
		return 0
	case rec.Node.Phase == protocol.CloudNodePaused:
		return diskHourly(pool, rec.Node.Spec)
	}
	return nodeHourly(pool, rec.Node.Spec, rec.Node.Price)
}

// budget is what one provider has cost in the UTC day so far, and what everything there costs per hour with the nodes that are about to exist.
type budget struct {
	spent float64
	// fixed goes on until the user ends it: the nodes that were approved one by one and the disks of the pool's nodes, which they keep when they are stopped. pool is what the pool's machines cost, which the daemon stops when the budget is used up.
	fixed, pool float64
	uncounted   int
	// rest is what is left of the day.
	rest time.Duration
	ends time.Time
}

// budgetLocked needs m.mu.
func (m *Manager) budgetLocked(provider string, now time.Time) (budget, error) {
	pool := m.o.Pool()
	today := now.UTC().Truncate(day)
	b := budget{ends: today.Add(day)}
	b.rest = b.ends.Sub(now)
	spans, err := m.o.Store.ListCloudSpend(today)
	if err != nil {
		return b, fmt.Errorf("what the cloud nodes have cost could not be read, so the budget is unknown: %w", err)
	}
	for _, s := range spans {
		if s.Provider != provider {
			continue
		}
		start, end := s.Start, s.End
		if start.Before(today) {
			start = today
		}
		if end.IsZero() {
			end = now
		}
		b.spent += max(end.Sub(start), 0).Hours() * s.HourlyUSD
	}
	for _, n := range m.nodes {
		node := n.rec.Node
		if node.Spec.Provider != provider {
			continue
		}
		if node.Phase != protocol.CloudNodeFailed && !priced(node.Price) {
			b.uncounted++
		}
		hourly := rate(pool, n.rec)
		if node.Phase == protocol.CloudNodeCreating {
			hourly = nodeHourly(pool, node.Spec, node.Price)
		}
		if disk := diskHourly(pool, node.Spec); node.Pool && hourly > 0 {
			b.fixed, b.pool = b.fixed+disk, b.pool+hourly-disk
		} else {
			b.fixed += hourly
		}
	}
	return b, nil
}

// allBudgetsLocked computes today's budget for every provider in catalog with a single ListCloudSpend query
// and a single pass over spend spans and nodes. Caller holds m.mu (read or write).
func (m *Manager) allBudgetsLocked(pool protocol.CloudPool, now time.Time) ([]budget, error) {
	today := now.UTC().Truncate(day)
	ends := today.Add(day)
	rest := ends.Sub(now)
	out := make([]budget, len(catalog))
	for i := range out {
		out[i].ends = ends
		out[i].rest = rest
	}
	spans, err := m.o.Store.ListCloudSpend(today)
	if err != nil {
		return nil, fmt.Errorf("what the cloud nodes have cost could not be read, so the budget is unknown: %w", err)
	}
	for _, s := range spans {
		idx, ok := catalogIdxByID[s.Provider]
		if !ok {
			continue
		}
		start, end := s.Start, s.End
		if start.Before(today) {
			start = today
		}
		if end.IsZero() {
			end = now
		}
		out[idx].spent += max(end.Sub(start), 0).Hours() * s.HourlyUSD
	}
	for _, n := range m.nodes {
		node := n.rec.Node
		idx, ok := catalogIdxByID[node.Spec.Provider]
		if !ok {
			continue
		}
		b := &out[idx]
		if node.Phase != protocol.CloudNodeFailed && !priced(node.Price) {
			b.uncounted++
		}
		hourly := rate(pool, n.rec)
		if node.Phase == protocol.CloudNodeCreating {
			hourly = nodeHourly(pool, node.Spec, node.Price)
		}
		if disk := diskHourly(pool, node.Spec); node.Pool && hourly > 0 {
			b.fixed, b.pool = b.fixed+disk, b.pool+hourly-disk
		} else {
			b.fixed += hourly
		}
	}
	return out, nil
}

func budgetToStatus(provider string, b budget, c protocol.CloudProviderConfig) *protocol.CloudBudget {
	limit := c.DailyBudget(provider)
	reserved := b.spent + b.fixed*b.rest.Hours()
	st := &protocol.CloudBudget{DailyUSD: limit, SpentUSD: b.spent, HourlyUSD: b.fixed + b.pool, Uncounted: b.uncounted, ResetsAt: b.ends}
	st.ReservedUSD = max(reserved, min(reserved+b.pool*b.rest.Hours(), limit))
	return st
}

// budgetStatus describes the budget of one provider, or returns nil when what was spent could not be read: a sum without it would be too low. It needs m.mu.
func (m *Manager) budgetStatus(provider string, c protocol.CloudProviderConfig, now time.Time) *protocol.CloudBudget {
	b, err := m.budgetLocked(provider, now)
	if err != nil {
		m.o.Logger.Warn("read cloud spend", "error", err)
		return nil
	}
	return budgetToStatus(provider, b, c)
}

// admit checks that a machine the user approves fits into its provider's budget today and on every later day, even if nobody destroys it. The nodes of the pool make room for it, so only what they have cost already counts. It needs m.mu.
func (m *Manager) admit(n protocol.CloudNode, e catalogEntry, c protocol.CloudProviderConfig, now time.Time) error {
	limit := c.DailyBudget(e.ID)
	if limit == 0 {
		return fmt.Errorf("the daily budget for %s is 0; raise cloud.%s.daily_budget_usd with `kaji daemon config set`", e.Name, e.ID)
	}
	b, err := m.budgetLocked(e.ID, now)
	if err != nil {
		return err
	}
	if !priced(n.Price) {
		return nil
	}
	hourly := b.fixed + nodeHourly(m.o.Pool(), n.Spec, n.Price)
	// The margin absorbs the rounding of the sums.
	if today, full := b.spent+hourly*b.rest.Hours(), hourly*day.Hours(); max(today, full) > limit+1e-9 {
		return fmt.Errorf("the daily budget for %s is %.2f USD, and with this machine its nodes could cost %.2f USD today and %.2f USD on a full day; destroy a node, or raise cloud.%s.daily_budget_usd with `kaji daemon config set`", e.Name, limit, today, full, e.ID)
	}
	return nil
}

// Budgets returns the budgets of the providers that have machines, or had some today.
func (m *Manager) Budgets(now time.Time) []protocol.HookCloud {
	cfg := m.o.Config()
	pool := m.o.Pool()
	m.mu.RLock()
	budgets, err := m.allBudgetsLocked(pool, now)
	m.mu.RUnlock()
	if err != nil {
		m.o.Logger.Warn("read cloud spend", "error", err)
		return nil
	}
	var out []protocol.HookCloud
	for i, e := range catalog {
		_, c := configuredWith(e, cfg)
		b := budgetToStatus(e.ID, budgets[i], c)
		if b.SpentUSD > 0 || b.ReservedUSD > 0 || b.Uncounted > 0 {
			out = append(out, protocol.HookCloud{Provider: e.ID, Budget: b})
		}
	}
	return out
}

// admits reports why the budget of a cloud has no room for a machine of the pool that costs more per hour. Unlike a node the user approved, it needs room for a while only.
func (b budget) admits(cloud protocol.CloudPoolCloud, more float64) string {
	if hourly := b.fixed + b.pool + more; hourly > cloud.HourlyCapUSD {
		return fmt.Sprintf("with it, everything that runs there would cost %.2f USD per hour, more than cloud_pool.hourly_cap_usd (%s)", hourly, protocol.FormatUSD(cloud.HourlyCapUSD))
	}
	b.pool += more
	if b.ahead(budgetAhead) > cloud.DailyCapUSD {
		return fmt.Sprintf("today's budget is used up: %.2f of %s USD are spent, or kept for what the pool cannot stop; it starts again at %s, or raise cloud.%s.daily_budget_usd", b.spent+b.fixed*b.rest.Hours(), protocol.FormatUSD(cloud.DailyCapUSD), b.ends.Local().Format("15:04"), cloud.Provider)
	}
	return ""
}

// admitsNode is admits for a new node, whose disk stays when it is stopped.
func (b budget) admitsNode(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) string {
	disk := diskHourly(pool, spec)
	b.fixed += disk
	return b.admits(pool.Cloud(spec.Provider), nodeHourly(pool, spec, price)-disk)
}

// ahead is what the day costs if the machines of the pool run for d and everything else to its end.
func (b budget) ahead(d time.Duration) float64 {
	return b.spent + b.fixed*b.rest.Hours() + b.pool*min(d, b.rest).Hours()
}
