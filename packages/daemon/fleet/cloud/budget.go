//go:build !js

package cloud

import (
	"fmt"
	"maps"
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

// configuredWith returns an account of a provider with cfg in place of the built-in defaults. known is false for a named account that is not in cfg.
func configuredWith(e catalogEntry, account string, cfg map[string]protocol.CloudProviderConfig) (_ catalogEntry, c protocol.CloudProviderConfig, known bool) {
	c, known = protocol.CloudAccountConfig(cfg, e.ID, account)
	e.Account = account
	if c.Region != "" {
		e.Region = c.Region
	}
	if c.InstanceType != "" {
		e.InstanceType = c.InstanceType
	}
	if len(c.AllowedTypes) > 0 {
		e.AllowedTypes = c.AllowedTypes
	}
	return e, c, known
}

// configured returns an account with the daemon's configuration in place of the built-in defaults.
func (m *Manager) configured(e catalogEntry, account string) (catalogEntry, protocol.CloudProviderConfig, bool) {
	return configuredWith(e, account, m.o.Config())
}

// title names the account for people.
func (e catalogEntry) title() string {
	if e.Account == "" {
		return e.Name
	}
	return e.Name + " (" + e.Account + ")"
}

// configPath is where the settings of the account are.
func (e catalogEntry) configPath() string { return protocol.CloudConfigPath(e.ID, e.Account) }

// allows checks a machine type against the list of the provider; without a list every type may be created.
func (e catalogEntry) allows(machineType string) error {
	if len(e.AllowedTypes) == 0 || slices.Contains(e.AllowedTypes, protocol.CloudAnyType) || slices.Contains(e.AllowedTypes, machineType) {
		return nil
	}
	return fmt.Errorf("%s is not one of the machine types allowed at %s (%s); change %s.allowed_types with `kaji daemon config set`", machineType, e.title(), strings.Join(e.AllowedTypes, ", "), e.configPath())
}

// priced reports whether a node counts against a budget. Prices in another currency do not, because no exchange rate is known here.
func priced(p protocol.CloudPrice) bool { return p.Known && p.Currency == usd }

// nodeHourly is what a running node costs per hour. What a disk and an address cost is known for the providers of the pool only.
func nodeHourly(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) float64 {
	hourly := pool.DiskHourly(spec.Provider, spec.DiskGB) + pool.AddressHourUSD[spec.Provider]
	if priced(price) {
		hourly += price.Hourly
	}
	return hourly
}

// sessionCost shares what a node costs per hour among its sessions, as far as the price is known in US dollars.
func sessionCost(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) protocol.CloudSessionCost {
	if !priced(price) {
		return protocol.CloudSessionCost{Sessions: pool.SessionsOn(spec.InstanceType)}
	}
	return pool.SessionCost(spec.InstanceType, nodeHourly(pool, spec, price))
}

// rate is what a node costs per hour now.
func rate(pool protocol.CloudPool, rec store.CloudNodeRecord) float64 {
	switch {
	case rec.RequestedAt.IsZero(), rec.Node.Phase == protocol.CloudNodeFailed:
		return 0
	case rec.Node.Phase == protocol.CloudNodePaused:
		return pool.StoppedHourly(rec.Node.Spec.Provider, rec.Node.Spec.DiskGB)
	}
	return nodeHourly(pool, rec.Node.Spec, rec.Node.Price)
}

// budget is what one account has cost in the UTC day so far, and what everything there costs per hour with the nodes that are about to exist.
type budget struct {
	spent float64
	// fixed goes on until the user ends it: the nodes that were approved one by one and what the pool's nodes cost even when they are stopped, such as their disks. pool is what the pool's machines cost, which the daemon stops when the budget is used up.
	fixed, pool float64
	uncounted   int
	// rest is what is left of the day.
	rest time.Duration
	ends time.Time
}

// budgets are those of all accounts that have nodes or had some today, by protocol.CloudAccountRef.
type budgets struct {
	by   map[string]*budget
	rest time.Duration
	ends time.Time
}

// of returns the budget of an account, which has cost nothing if it is not listed.
func (s budgets) of(ref string) budget {
	if b := s.by[ref]; b != nil {
		return *b
	}
	return budget{rest: s.rest, ends: s.ends}
}

// entry returns the budget of an account to add to.
func (s budgets) entry(ref string) *budget {
	b := s.by[ref]
	if b == nil {
		b = &budget{rest: s.rest, ends: s.ends}
		s.by[ref] = b
	}
	return b
}

// hourly is what cloud_pool.hourly_cap_usd bounds: everything in the accounts of the pool, and its nodes in accounts that it no longer uses.
func (s budgets) hourly(pool protocol.CloudPool) float64 {
	sum := 0.0
	for ref, b := range s.by {
		sum += b.pool
		if _, ok := pool.Account(ref); ok {
			sum += b.fixed
		}
	}
	return sum
}

// budgetsLocked adds up today's budgets with a single query. It needs m.mu (read or write).
func (m *Manager) budgetsLocked(pool protocol.CloudPool, now time.Time) (budgets, error) {
	today := now.UTC().Truncate(day)
	out := budgets{by: map[string]*budget{}, ends: today.Add(day)}
	out.rest = out.ends.Sub(now)
	spans, err := m.o.Store.ListCloudSpend(today)
	if err != nil {
		return out, fmt.Errorf("what the cloud nodes have cost could not be read, so the budget is unknown: %w", err)
	}
	for _, s := range spans {
		start, end := s.Start, s.End
		if start.Before(today) {
			start = today
		}
		if end.IsZero() {
			end = now
		}
		out.entry(s.Account).spent += max(end.Sub(start), 0).Hours() * s.HourlyUSD
	}
	for _, n := range m.nodes {
		node := n.rec.Node
		b := out.entry(node.Spec.AccountRef())
		if node.Phase != protocol.CloudNodeFailed && !priced(node.Price) {
			b.uncounted++
		}
		hourly := rate(pool, n.rec)
		if node.Phase == protocol.CloudNodeCreating {
			hourly = nodeHourly(pool, node.Spec, node.Price)
		}
		if stopped := pool.StoppedHourly(node.Spec.Provider, node.Spec.DiskGB); node.Pool && hourly > 0 {
			b.fixed, b.pool = b.fixed+stopped, b.pool+hourly-stopped
		} else {
			b.fixed += hourly
		}
	}
	return out, nil
}

func budgetToStatus(b budget, c protocol.CloudProviderConfig) *protocol.CloudBudget {
	limit := c.DailyBudget()
	reserved := b.spent + b.fixed*b.rest.Hours()
	st := &protocol.CloudBudget{DailyUSD: limit, SpentUSD: b.spent, HourlyUSD: b.fixed + b.pool, Uncounted: b.uncounted, ResetsAt: b.ends}
	st.ReservedUSD = max(reserved, min(reserved+b.pool*b.rest.Hours(), limit))
	return st
}

// accounts lists the default account of every provider and, after each, its named ones: those of the configuration, and those in also, since an account that was taken out of the configuration can still have nodes.
func accounts(cfg map[string]protocol.CloudProviderConfig, also budgets) []catalogEntry {
	var out []catalogEntry
	for _, e := range catalog {
		names := slices.Collect(maps.Keys(cfg[e.ID].Accounts))
		for ref := range also.by {
			if provider, account, _ := protocol.SplitCloudAccount(ref); provider == e.ID && account != "" {
				names = append(names, account)
			}
		}
		slices.Sort(names)
		for _, name := range append([]string{""}, slices.Compact(names)...) {
			e, _, _ := configuredWith(e, name, cfg)
			out = append(out, e)
		}
	}
	return out
}

// admit checks that a machine the user approves fits into its account's budget today and on every later day, even if nobody destroys it. The nodes of the pool make room for it, so only what they have cost already counts. It needs m.mu.
func (m *Manager) admit(n protocol.CloudNode, e catalogEntry, c protocol.CloudProviderConfig, now time.Time) error {
	limit := c.DailyBudget()
	if limit == 0 {
		return fmt.Errorf("the daily budget for %s is 0; raise %s.daily_budget_usd with `kaji daemon config set`", e.title(), e.configPath())
	}
	pool := m.o.Pool()
	all, err := m.budgetsLocked(pool, now)
	if err != nil {
		return err
	}
	if !priced(n.Price) {
		return nil
	}
	b := all.of(e.Ref())
	hourly := b.fixed + nodeHourly(pool, n.Spec, n.Price)
	// The margin absorbs the rounding of the sums.
	if today, full := b.spent+hourly*b.rest.Hours(), hourly*day.Hours(); max(today, full) > limit+1e-9 {
		return fmt.Errorf("the daily budget for %s is %.2f USD, and with this machine its nodes could cost %.2f USD today and %.2f USD on a full day; destroy a node, use another account, or raise %s.daily_budget_usd with `kaji daemon config set`", e.title(), limit, today, full, e.configPath())
	}
	return nil
}

// Budgets returns the budgets of the accounts that have machines, or had some today.
func (m *Manager) Budgets(now time.Time) []protocol.HookCloud {
	cfg := m.o.Config()
	m.mu.RLock()
	all, err := m.budgetsLocked(m.o.Pool(), now)
	m.mu.RUnlock()
	if err != nil {
		m.o.Logger.Warn("read cloud spend", "error", err)
		return nil
	}
	var out []protocol.HookCloud
	for _, e := range accounts(cfg, all) {
		_, c, _ := configuredWith(e, e.Account, cfg)
		b := budgetToStatus(all.of(e.Ref()), c)
		if b.SpentUSD > 0 || b.ReservedUSD > 0 || b.Uncounted > 0 {
			out = append(out, protocol.HookCloud{Provider: e.ID, Account: e.Account, Budget: b})
		}
	}
	return out
}

// admits reports why there is no room in an account for a machine of the pool that costs more per hour, and stopped per hour also when it is stopped. Unlike a node the user approved, it needs room for a while only.
func (s budgets) admits(pool protocol.CloudPool, a protocol.CloudPoolAccount, stopped, more float64) string {
	if hourly := s.hourly(pool) + stopped + more; hourly > pool.HourlyCapUSD {
		return fmt.Sprintf("with it, everything that runs would cost %.2f USD per hour, more than cloud_pool.hourly_cap_usd (%s)", hourly, protocol.FormatUSD(pool.HourlyCapUSD))
	}
	b := s.of(a.Ref())
	b.fixed += stopped
	b.pool += more
	if b.ahead(budgetAhead) > a.DailyCapUSD {
		return fmt.Sprintf("today's budget is used up: %.2f of %s USD are spent, or kept for what the pool cannot stop; it starts again at %s, or raise %s.daily_budget_usd", b.spent+b.fixed*b.rest.Hours(), protocol.FormatUSD(a.DailyCapUSD), b.ends.Local().Format("15:04"), protocol.CloudConfigPath(a.Provider, a.Account))
	}
	return ""
}

// admitsNode is admits for a new node, whose disk stays when it is stopped.
func (s budgets) admitsNode(pool protocol.CloudPool, a protocol.CloudPoolAccount, spec protocol.CloudNodeSpec, price protocol.CloudPrice) string {
	stopped := pool.StoppedHourly(a.Provider, spec.DiskGB)
	return s.admits(pool, a, stopped, nodeHourly(pool, spec, price)-stopped)
}

// ahead is what the day costs if the machines of the pool run for d and everything else to its end.
func (b budget) ahead(d time.Duration) float64 {
	return b.spent + b.fixed*b.rest.Hours() + b.pool*min(d, b.rest).Hours()
}
