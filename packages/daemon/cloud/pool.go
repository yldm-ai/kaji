//go:build !js

package cloud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	budgetInterval = time.Minute
	// budgetReserve is how far ahead of the daily cap the nodes are stopped, since each looks once per budgetInterval and stopping takes a while.
	budgetReserve = 5 * time.Minute
	// budgetAhead is how much running time has to be left in the day's budget for a node to be worth starting.
	budgetAhead = time.Hour

	growTimeout = 3 * time.Minute
	// growBackoff follows a node that failed, budgetBackoff one that the budget did not cover. Both hold for its cloud only.
	growBackoff   = 10 * time.Minute
	budgetBackoff = time.Minute
	// waitingFor is how long work that waits is remembered after it last asked for a node.
	waitingFor = 15 * time.Second
	alertedKey = "cloud.alerted"
	// settling is how long a node that became ready still counts as on its way, until placement has seen it and given it the work it was made for.
	settling = 30 * time.Second
)

// backoff keeps the pool from creating nodes at one cloud for a while, for a reason.
type backoff struct {
	until time.Time
	why   string
}

func cloudName(provider string) string { return cmp.Or(catalogByID[provider].Name, provider) }

// notAllowed reports why the pool's list of machine types does not cover a node.
func notAllowed(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) string {
	cloud := pool.Cloud(spec.Provider)
	listed, ok := cloud.Types[spec.InstanceType]
	switch {
	case !pool.Enabled:
		return "the pool is off; `kaji cloud pool enable` approves its machine types and budget once"
	case !cloud.Covered || spec.Region != cloud.Region:
		var places []string
		for _, c := range pool.Covered() {
			places = append(places, c.Provider+" in "+c.Region)
		}
		why := "the pool covers " + strings.Join(places, " and ") + " only"
		if !cloud.Covered && slices.Contains(protocol.CloudPoolProviders, spec.Provider) {
			why += "; `kaji cloud pool enable " + spec.Provider + "` adds " + cloudName(spec.Provider)
		}
		return why
	case !ok:
		return spec.InstanceType + " is not in " + cloud.Setting("types")
	case price.Known && price.Currency != usd:
		return "its price is in " + price.Currency + ", and the budget is in US dollars"
	case price.Known && price.Hourly > listed*1.001:
		return fmt.Sprintf("it costs %s USD per hour, more than the %s in %s", protocol.FormatUSD(price.Hourly), protocol.FormatUSD(listed), cloud.Setting("types"))
	}
	return ""
}

// coversLocked reports why the pool may not create a node, or "". It needs m.mu.
func (m *Manager) coversLocked(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) (string, error) {
	if why := notAllowed(pool, spec, price); why != "" {
		return why, nil
	}
	b, err := m.budgetLocked(spec.Provider, time.Now())
	if err != nil {
		return "", err
	}
	return b.admitsNode(pool, spec, price), nil
}

// usual is the node that the pool creates at a cloud for work that asks for nothing special.
func usual(pool protocol.CloudPool, c protocol.CloudPoolCloud) (protocol.CloudNodeSpec, protocol.CloudPrice) {
	return protocol.CloudNodeSpec{Provider: c.Provider, InstanceType: c.DefaultType, DiskGB: pool.DiskGB}, protocol.CloudPrice{Known: true, Hourly: c.Types[c.DefaultType], Currency: usd}
}

// cheapestFirst returns the clouds of the pool by what their usual node costs, and those that cost the same in the order of the configuration.
func cheapestFirst(pool protocol.CloudPool) []protocol.CloudPoolCloud {
	clouds := pool.Covered()
	cost := func(c protocol.CloudPoolCloud) float64 {
		spec, price := usual(pool, c)
		return nodeHourly(pool, spec, price)
	}
	slices.SortStableFunc(clouds, func(a, b protocol.CloudPoolCloud) int { return cmp.Compare(cost(a), cost(b)) })
	return clouds
}

// blockedLocked is why the pool would create no usual node at a cloud now, or "". It needs m.mu.
func (m *Manager) blockedLocked(pool protocol.CloudPool, c protocol.CloudPoolCloud, signedIn bool, b budget, now time.Time) string {
	if !signedIn {
		return noCredentials(c.Provider).Error()
	}
	spec, price := usual(pool, c)
	if why := b.admitsNode(pool, spec, price); why != "" {
		return why
	}
	if off := m.backoffs[c.Provider]; now.Before(off.until) {
		return off.why
	}
	return ""
}

// poolStatus describes the pool. providers and budgets are in the order of the catalog, and budgets are missing if what was spent could not be read. It needs m.mu.
func (m *Manager) poolStatus(pool protocol.CloudPool, providers []protocol.CloudProvider, budgets []budget, spendErr error, now time.Time) protocol.CloudPoolStatus {
	st := protocol.CloudPoolStatus{Enabled: pool.Enabled, DailyAlertUSD: pool.DailyAlertUSD, HourlyCapUSD: pool.HourlyCapUSD}
	var blocked []protocol.CloudPoolCloudStatus
	for _, c := range pool.Covered() {
		s := protocol.CloudPoolCloudStatus{Provider: c.Provider}
		if pool.Enabled && spendErr != nil {
			s.Blocked = spendErr.Error()
		} else if pool.Enabled {
			i := catalogIdxByID[c.Provider]
			s.Blocked = m.blockedLocked(pool, c, providers[i].Configured, budgets[i], now)
		}
		if s.Blocked != "" {
			blocked = append(blocked, s)
		}
		st.Clouds = append(st.Clouds, s)
	}
	if len(st.Clouds) > 0 {
		st.Provider = st.Clouds[0].Provider
	}
	if len(blocked) > 0 && len(blocked) == len(st.Clouds) {
		st.Blocked = reasons(blocked)
	}
	return st
}

// reasons joins why several clouds get no node, and names them if there is more than one.
func reasons(blocked []protocol.CloudPoolCloudStatus) string {
	if len(blocked) == 1 {
		return blocked[0].Blocked
	}
	out := make([]string, len(blocked))
	for i, s := range blocked {
		out[i] = cloudName(s.Provider) + ": " + s.Blocked
	}
	return strings.Join(out, "; ")
}

// pick chooses the cloud for a node whose request names none: the cheapest one of the pool that has the type and the region, credentials and room in its budget. A request that no cloud of the pool fits goes to the first one, as does any while the pool is off.
func (m *Manager) pick(pool protocol.CloudPool, spec protocol.CloudNodeSpec) string {
	covered := pool.Covered()
	if len(covered) == 0 {
		return ""
	}
	first := covered[0].Provider
	// Zones and networks have names of one cloud, which does not tell which one that is.
	if !pool.Enabled || len(covered) == 1 || spec.Zone+spec.Subnet+spec.SecurityGroup != "" {
		return first
	}
	config := m.o.Config()
	now := time.Now()
	fallback := ""
	for _, c := range cheapestFirst(pool) {
		if _, ok := c.Types[cmp.Or(spec.InstanceType, c.DefaultType)]; !ok || spec.Region != "" && spec.Region != c.Region {
			continue
		}
		if spec.Image != "" && spec.Image != protocol.CloudStockImage && !slices.Contains(protocol.CloudImageLayers, spec.Image) && !slices.Contains(config[c.Provider].Layers(), spec.Image) {
			continue
		}
		_, signedIn, err := m.o.Secrets.GetInternal(credentialsKey(c.Provider))
		if signedIn = signedIn && err == nil; signedIn && fallback == "" {
			fallback = c.Provider
		}
		c.DefaultType = cmp.Or(spec.InstanceType, c.DefaultType)
		m.mu.Lock()
		b, err := m.budgetLocked(c.Provider, now)
		free := err == nil && m.blockedLocked(pool, c, signedIn, b, now) == ""
		m.mu.Unlock()
		if free {
			return c.Provider
		}
	}
	return cmp.Or(fallback, first)
}

// govern reports once a day of each cloud that its budget is running out.
func (m *Manager) govern() {
	for {
		m.alert()
		if sleep(m.ctx, budgetInterval) != nil {
			return
		}
	}
}

func (m *Manager) alert() {
	pool := m.o.Pool()
	if pool.DailyAlertUSD == 0 {
		return
	}
	for _, c := range pool.Covered() {
		m.mu.Lock()
		b := m.budgetStatus(c.Provider, m.o.Config()[c.Provider], time.Now())
		m.mu.Unlock()
		if b == nil || b.SpentUSD < pool.DailyAlertUSD {
			continue
		}
		key, today := alertedKey+"."+c.Provider, time.Now().UTC().Format(time.DateOnly)
		if last, _, err := m.o.Secrets.GetInternal(key); err != nil || last == today {
			continue
		}
		if err := m.o.Secrets.SetInternal(key, today); err != nil {
			m.o.Logger.Warn("save cloud alert", "error", err)
			continue
		}
		m.o.Logger.Warn("cloud nodes passed the daily alert", "provider", c.Provider, "spentUsd", fmt.Sprintf("%.2f", b.SpentUSD), "budgetUsd", b.DailyUSD)
		m.o.OnAlert(c.Provider, *b)
	}
}

// overBudget reports whether the nodes of the pool at a cloud have to stop now. Those the user approved one by one go on, and what they cost until the end of the day is kept for them.
func (m *Manager) overBudget(provider string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := m.budgetLocked(provider, time.Now())
	return err == nil && b.ahead(budgetReserve) >= m.o.Pool().Cloud(provider).DailyCapUSD
}

// hold stops a ready node of the pool because the budget is used up: one without work or unsaved changes is destroyed, any other is stopped with its disk and goes on later.
func (m *Manager) hold(n *node, a protocol.CloudActivity) {
	rec := m.record(n)
	if len(a.Working)+len(a.Unsaved) == 0 {
		n.quiet.Lock()
		err := m.quiesce(n.step, n, func(a protocol.CloudActivity) error {
			if len(a.Working)+len(a.Unsaved) > 0 {
				return errors.New("the node has work again")
			}
			return nil
		})
		if err == nil {
			err = m.condemn(n, "")
		}
		n.quiet.Unlock()
		if err == nil {
			m.o.Logger.Info("destroying cloud node, as the budget is used up", "node", rec.Node.ID)
		}
		return
	}
	p, err := m.provider(rec.Node.Spec.Provider)
	if err == nil {
		pauser, ok := p.(Pauser)
		if !ok {
			err = errors.New("its provider cannot stop machines")
		} else {
			ctx, cancel := context.WithTimeout(n.step, callTimeout)
			err = pauser.Stop(ctx, m.request(rec))
			cancel()
		}
	}
	if err != nil {
		m.o.Logger.Error("stop cloud node over budget", "node", rec.Node.ID, "error", err)
		return
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		// Its EveryAPI token works only from the address that the machine gives up now.
		rec.Node.Phase, rec.Node.IdleSince, rec.TokenDone = protocol.CloudNodePaused, nil, false
		rec.Node.Detail = "Stopped because today's budget is used up; it goes on when the budget allows"
	}); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Error("save cloud node", "node", rec.Node.ID, "error", err)
	}
	m.event(protocol.HookCloudPaused, rec.Node, protocol.HookCloud{CostUSD: m.costOf(rec.Node.ID)})
	m.o.Logger.Info("stopped cloud node, as the budget is used up", "node", rec.Node.ID)
}

// waitForBudget returns once a stopped node may run again and its machine was started, or when the node is to be destroyed.
func (m *Manager) waitForBudget(n *node) {
	for sleep(n.step, budgetInterval) == nil {
		rec := m.record(n)
		p, err := m.provider(rec.Node.Spec.Provider)
		if err != nil {
			continue
		}
		pauser, ok := p.(Pauser)
		if !ok {
			return
		}
		if !m.resume(n) {
			continue
		}
		ctx, cancel := context.WithTimeout(n.step, callTimeout)
		err = pauser.Start(ctx, m.request(rec))
		cancel()
		if err == nil {
			return
		}
		// Such as a machine that is still stopping.
		if err := m.change(n, func(r *store.CloudNodeRecord) {
			r.Node.Phase, r.Node.Detail = rec.Node.Phase, "It could not be started: "+err.Error()
		}); err != nil && !errors.Is(err, errDestroying) {
			m.o.Logger.Warn("save cloud node", "node", rec.Node.ID, "error", err)
		}
	}
}

// resume takes the room for a stopped node in the budget, if there is any.
func (m *Manager) resume(n *node) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.o.Pool()
	provider := n.rec.Node.Spec.Provider
	b, err := m.budgetLocked(provider, time.Now())
	if err != nil || b.admits(pool.Cloud(provider), nodeHourly(pool, n.rec.Node.Spec, n.rec.Node.Price)-rate(pool, n.rec)) != "" {
		return false
	}
	return m.changeLocked(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Address, rec.Node.Detail = protocol.CloudNodeBooting, "", "Starting again"
	}) == nil
}

// Want is work that waits for a host.
type Want struct {
	// Key tells one piece of waiting work from another.
	Key string
	// Repo is the address of its repository, Provider the agent provider it needs, if it names one.
	Repo, Provider string
}

// Grow asks for a node for work that no host can take, and is repeated while the work waits. It reports whether one is on its way, and otherwise why not; an empty reason means that the pool is off.
func (m *Manager) Grow(w Want) (coming bool, why string) {
	pool := m.o.Pool()
	if !pool.Enabled {
		return false, ""
	}
	if w.Provider != "" && len(pool.Providers) > 0 && !slices.Contains(pool.Providers, w.Provider) {
		return false, w.Provider + " is not in cloud_pool.providers"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, "the daemon is stopping"
	}
	now := time.Now()
	m.waiting[w.Key] = now
	waiting := 0
	for key, at := range m.waiting {
		if now.Sub(at) > waitingFor {
			delete(m.waiting, key)
		} else {
			waiting++
		}
	}
	nodes := 0
	for _, n := range m.nodes {
		node := n.rec.Node
		if !node.Pool || node.Spec.Exclusive {
			continue
		}
		switch node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			nodes++
		case protocol.CloudNodeReady:
			if node.ReadyAt != nil && now.Sub(*node.ReadyAt) < settling {
				nodes++
			}
		}
	}
	// One at a time, so that each sees what the one before it costs.
	if m.growing || nodes*pool.SessionsPerNode >= waiting {
		return true, ""
	}
	var resting []protocol.CloudPoolCloudStatus
	clouds := pool.Covered()
	for _, c := range clouds {
		if off := m.backoffs[c.Provider]; now.Before(off.until) {
			resting = append(resting, protocol.CloudPoolCloudStatus{Provider: c.Provider, Blocked: off.why})
		}
	}
	if len(resting) == len(clouds) {
		return nodes > 0, reasons(resting)
	}
	m.growing = true
	m.wg.Go(func() { m.grow(w, pool) })
	return true, ""
}

// grow creates a node at the cheapest cloud of the pool that can take one. A cloud that cannot is left alone for a while, so that the next one gets the work.
func (m *Manager) grow(w Want, pool protocol.CloudPool) {
	var failed []protocol.CloudPoolCloudStatus
	made := false
	for _, c := range cheapestFirst(pool) {
		m.mu.Lock()
		off := m.backoffs[c.Provider]
		m.mu.Unlock()
		if time.Now().Before(off.until) {
			continue
		}
		why, wait := m.order(w, c)
		if made = why == ""; made || m.ctx.Err() != nil {
			break
		}
		failed = append(failed, protocol.CloudPoolCloudStatus{Provider: c.Provider, Blocked: why})
		m.mu.Lock()
		m.backoffs[c.Provider] = backoff{time.Now().Add(wait), why}
		m.mu.Unlock()
	}
	m.mu.Lock()
	m.growing = false
	m.mu.Unlock()
	if len(failed) == 0 || m.ctx.Err() != nil {
		return
	}
	if made {
		m.o.Logger.Info("a cloud node was created at another cloud of the pool", "reason", reasons(failed))
	} else {
		m.o.Logger.Warn("no cloud node for waiting work", "reason", reasons(failed))
	}
}

// order creates the usual node of one cloud, or reports why not and how long to wait before the next try there.
func (m *Manager) order(w Want, c protocol.CloudPoolCloud) (why string, wait time.Duration) {
	ctx, cancel := context.WithTimeout(m.ctx, growTimeout)
	defer cancel()
	q, err := m.Quote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: c.Provider, Repo: w.Repo, InstanceType: c.DefaultType}})
	if err != nil {
		return err.Error(), growBackoff
	}
	if !q.Covered {
		return q.NotCovered, budgetBackoff
	}
	if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true}); err != nil {
		return err.Error(), budgetBackoff
	}
	return "", 0
}

// Coming describes the pool's nodes that are not ready yet.
func (m *Manager) Coming() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, n := range m.nodes {
		switch node := n.rec.Node; node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			if node.Pool {
				detail := node.Detail
				if detail == "" {
					detail = string(node.Phase)
				}
				out = append(out, displayName(node)+": "+detail)
			}
		}
	}
	slices.Sort(out)
	return strings.Join(out, "; ")
}
