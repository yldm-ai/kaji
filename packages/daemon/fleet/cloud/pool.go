//go:build !js

package cloud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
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
	// growBackoff follows a node that failed, budgetBackoff one that the budget did not cover.
	growBackoff   = 10 * time.Minute
	budgetBackoff = time.Minute
	// typeBackoff follows a machine type that the account may not have. One that is only sold out is tried again after growBackoff. Other types are tried meanwhile.
	typeBackoff = time.Hour
	// leastOtherUSD is the hourly price from which a machine takes the place of a refused one. Those with 8 GB of memory, which two sessions need, start there.
	leastOtherUSD = 0.08
	// waitingFor is how long work that waits is remembered after it last asked for a node.
	waitingFor = 15 * time.Second
	// alertedKey is followed by the account, and holds the day of its last alert.
	alertedKey = "cloud.alerted."
	// settling is how long a node that became ready still counts as on its way, until placement has seen it and given it the work it was made for.
	settling = 30 * time.Second
)

// notAllowed reports why the pool's list of machine types does not cover a node.
func notAllowed(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) string {
	listed, ok := pool.Types[spec.InstanceType]
	account, pooled := pool.Account(spec.AccountRef())
	switch {
	case !pool.Enabled:
		return "the pool is off; `kaji cloud pool enable` approves its machine types and budget once"
	case !pooled || spec.Region != account.Region:
		places := make([]string, len(pool.Accounts))
		for i, a := range pool.Accounts {
			places[i] = a.Ref() + " in " + a.Region
		}
		return "the pool covers " + strings.Join(places, ", ") + " only"
	case !ok:
		return spec.InstanceType + " is not in cloud_pool.types"
	case price.Known && price.Currency != usd:
		return "its price is in " + price.Currency + ", and the budget is in US dollars"
	case price.Known && price.Hourly > listed*1.001:
		return fmt.Sprintf("it costs %s USD per hour, more than the %s in cloud_pool.types", protocol.FormatUSD(price.Hourly), protocol.FormatUSD(listed))
	}
	return ""
}

// coversLocked reports why the pool may not create a node, or "". It needs m.mu.
func (m *Manager) coversLocked(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) (string, error) {
	if why := notAllowed(pool, spec, price); why != "" {
		return why, nil
	}
	all, err := m.budgetsLocked(pool, time.Now())
	if err != nil {
		return "", err
	}
	account, _ := pool.Account(spec.AccountRef())
	return all.admitsNode(pool, account, spec, price), nil
}

// joinReasons says for each account why nothing is created there, or "" if one of them has no reason against it.
func joinReasons(pool protocol.CloudPool, reason func(a protocol.CloudPoolAccount) string) string {
	var out []string
	for _, a := range pool.Accounts {
		why := reason(a)
		if why == "" {
			return ""
		}
		if len(pool.Accounts) > 1 {
			why = a.Ref() + ": " + why
		}
		out = append(out, why)
	}
	return strings.Join(out, "; ")
}

// noCredentials is why an account nobody signed in to gets no node.
func noCredentials(ref string) string {
	return "there are no credentials; run `kaji cloud login " + ref + "`"
}

// signedIn reports whether the daemon has credentials for an account. One whose secret cannot be read counts, so that the attempt says what is wrong.
func (m *Manager) signedIn(ref string) bool {
	_, ok, err := m.o.Secrets.GetInternal(credentialsKey(ref))
	return ok || err != nil
}

func typeKey(ref, machineType string) string { return ref + " " + machineType }

// typeFor is the machine type of the next node in an account for w: the first one of its tier that is not refused, or else what standard work gets, unless w needs the cores. An account without a type for the tier counts as one that refused more than any other. It needs m.mu.
func (m *Manager) typeFor(pool protocol.CloudPool, a protocol.CloudPoolAccount, w Want, now time.Time) (machineType string, refused int) {
	if w.Tier == protocol.TaskTierLight || w.Tier == protocol.TaskTierHeavy {
		if e, err := lookup(a.Provider); err == nil {
			e, _, _ = m.configured(e, a.Account)
			for _, name := range pool.TierTypes(a, w.Tier) {
				if e.allows(name) != nil {
					continue
				}
				if !now.Before(m.typeWaits[typeKey(a.Ref(), name)].until) {
					return name, refused
				}
				refused++
			}
		}
		refused += len(pool.Types)
	}
	machineType, n := m.standardType(pool, a, now)
	if w.Suits && !w.Tier.Suits(protocol.CloudTypeCores(machineType)) {
		machineType = ""
	}
	return machineType, refused + n
}

// standardType is the machine type of the next node in an account for standard work: its default one, or while that is refused the most expensive approved one that costs no more, and one that is too small for builds only after all others. It is empty when all were refused; refused counts them. It needs m.mu.
func (m *Manager) standardType(pool protocol.CloudPool, a protocol.CloudPoolAccount, now time.Time) (machineType string, refused int) {
	held := func(name string) bool { return now.Before(m.typeWaits[typeKey(a.Ref(), name)].until) }
	if !held(a.DefaultType) {
		return a.DefaultType, 0
	}
	refused = 1
	e, err := lookup(a.Provider)
	if err != nil {
		return "", refused
	}
	e, _, _ = m.configured(e, a.Account)
	for name, price := range pool.Types {
		switch {
		case name == a.DefaultType || protocol.CloudTypeProvider(name) != a.Provider || price > pool.Types[a.DefaultType] || price < leastOtherUSD || e.allows(name) != nil:
		case held(name):
			refused++
		case machineType != "" && protocol.SmallCloudType(name) != protocol.SmallCloudType(machineType):
			if protocol.SmallCloudType(machineType) {
				machineType = name
			}
		case machineType == "" || cmp.Or(cmp.Compare(price, pool.Types[machineType]), strings.Compare(machineType, name)) > 0:
			machineType = name
		}
	}
	return machineType, refused
}

// heldLocked is why accounts get no node for w for now: the last one failed, every machine type was refused, or none is large enough. It needs m.mu.
func (m *Manager) heldLocked(pool protocol.CloudPool, w Want, now time.Time) map[string]growWait {
	out := maps.Clone(m.growWaits)
	for _, a := range pool.Accounts {
		if name, _ := m.typeFor(pool, a, w, now); name != "" || now.Before(out[a.Ref()].until) {
			continue
		}
		why := m.typeWaits[typeKey(a.Ref(), a.DefaultType)]
		if !now.Before(why.until) {
			why = growWait{now.Add(growBackoff), fmt.Sprintf("no approved machine type with %d or more cores can be had", w.Tier.MinCores())}
		}
		out[a.Ref()] = why
	}
	return out
}

// growHeld is why every account is held back, or "".
func (m *Manager) growHeld(pool protocol.CloudPool, waits map[string]growWait, now time.Time) string {
	return joinReasons(pool, func(a protocol.CloudPoolAccount) string {
		if !m.signedIn(a.Ref()) {
			return noCredentials(a.Ref())
		}
		if w := waits[a.Ref()]; now.Before(w.until) {
			return w.why
		}
		return ""
	})
}

// poolBlocked is why no node would be created for waiting work now, or "".
func poolBlocked(pool protocol.CloudPool, all budgets, signedIn map[string]bool, waits map[string]growWait, now time.Time) string {
	return joinReasons(pool, func(a protocol.CloudPoolAccount) string {
		if !signedIn[a.Ref()] {
			return noCredentials(a.Ref())
		}
		spec := protocol.CloudNodeSpec{Provider: a.Provider, Account: a.Account, Region: a.Region, InstanceType: a.DefaultType, DiskGB: pool.DiskGB}
		if why := all.admitsNode(pool, a, spec, protocol.CloudPrice{Known: true, Hourly: pool.Types[a.DefaultType], Currency: usd}); why != "" {
			return why
		}
		if w := waits[a.Ref()]; now.Before(w.until) {
			return w.why
		}
		return ""
	})
}

// candidates lists the accounts of the pool in the order in which they are tried: those that refused the fewest machine types first, so that a second type waits until every provider was asked for its first, then by cloud_pool.prefer, or for light work by where a small machine is cheapest, then the one with the most of today's budget left first, so that new nodes spread over the accounts of a provider, and among equals the order of cloud_pool.accounts.
func (m *Manager) candidates(pool protocol.CloudPool, w Want) []protocol.CloudPoolAccount {
	out := slices.Clone(pool.Accounts)
	m.mu.RLock()
	now := time.Now()
	all, err := m.budgetsLocked(pool, now)
	refused := make(map[string]int, len(out))
	for _, a := range out {
		_, refused[a.Ref()] = m.typeFor(pool, a, w, now)
	}
	m.mu.RUnlock()
	if err != nil {
		return out // each of them will be refused with this error
	}
	left := func(a protocol.CloudPoolAccount) float64 { return a.DailyCapUSD - all.of(a.Ref()).ahead(budgetAhead) }
	prefer := pool.PreferFor(w.Tier)
	rank := func(a protocol.CloudPoolAccount) int {
		if i := slices.Index(prefer, a.Provider); i >= 0 {
			return i
		}
		return len(prefer)
	}
	slices.SortStableFunc(out, func(a, b protocol.CloudPoolAccount) int {
		return cmp.Or(cmp.Compare(refused[a.Ref()], refused[b.Ref()]), cmp.Compare(rank(a), rank(b)), cmp.Compare(left(b), left(a)))
	})
	return out
}

// govern reports once a day that the budget is running out.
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
	today := time.Now().UTC().Format(time.DateOnly)
	for _, c := range m.Budgets(time.Now()) {
		if _, ok := pool.Account(c.Ref()); !ok || c.Budget.SpentUSD < pool.DailyAlertUSD {
			continue
		}
		key := alertedKey + c.Ref()
		if last, _, err := m.o.Secrets.GetInternal(key); err != nil || last == today {
			continue
		}
		if err := m.o.Secrets.SetInternal(key, today); err != nil {
			m.o.Logger.Warn("save cloud alert", "error", err)
			continue
		}
		m.o.Logger.Warn("cloud nodes passed the daily alert", "account", c.Ref(), "spentUsd", fmt.Sprintf("%.2f", c.Budget.SpentUSD), "budgetUsd", c.Budget.DailyUSD)
		m.o.OnAlert(c)
	}
}

// pays returns the account that a node of the pool belongs to, also when the pool no longer uses it.
func (m *Manager) pays(pool protocol.CloudPool, spec protocol.CloudNodeSpec) protocol.CloudPoolAccount {
	if a, ok := pool.Account(spec.AccountRef()); ok {
		return a
	}
	c, _ := protocol.CloudAccountConfig(m.o.Config(), spec.Provider, spec.Account)
	return protocol.CloudPoolAccount{Provider: spec.Provider, Account: spec.Account, DailyCapUSD: c.DailyBudget()}
}

// overBudget reports whether the budget of its account makes a node of the pool stop now. Those the user approved one by one go on, and what they cost until the end of the day is kept for them.
func (m *Manager) overBudget(n *node) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.o.Pool()
	account := m.pays(pool, n.rec.Node.Spec)
	all, err := m.budgetsLocked(pool, time.Now())
	return err == nil && all.of(account.Ref()).ahead(budgetReserve) >= account.DailyCapUSD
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
	p, err := m.provider(rec.Node.Spec)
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
		rec.Node.Phase, rec.Node.IdleSince, rec.Node.OverdueSince, rec.TokenDone = protocol.CloudNodePaused, nil, nil, false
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
		p, err := m.provider(rec.Node.Spec)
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
		if m.startMachine(n, pauser) {
			return
		}
	}
}

// startMachine asks the provider to start the machine of a node that resume took the room for. When that fails, the node waits for the budget again.
func (m *Manager) startMachine(n *node, pauser Pauser) bool {
	rec := m.record(n)
	// Longer than other calls, as Google Cloud says only at the end whether it has a machine.
	ctx, cancel := context.WithTimeout(n.step, requestTimeout)
	defer cancel()
	err := pauser.Start(ctx, m.request(rec))
	if err == nil {
		return true
	}
	// Such as a machine that is still stopping.
	if err := m.change(n, func(r *store.CloudNodeRecord) {
		r.Node.Phase, r.Node.Detail = protocol.CloudNodePaused, "It could not be started: "+err.Error()
	}); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Warn("save cloud node", "node", rec.Node.ID, "error", err)
	}
	return false
}

// startAgain goes on with a node that was being started again when the daemon ended. resume saves that before the provider is asked, so the machine may still be stopped. Providers leave one alone that runs already. Without room in the budget by now, it is stopped as any other.
func (m *Manager) startAgain(n *node) {
	if m.overBudget(n) {
		m.hold(n, protocol.CloudActivity{Working: []string{"what it was stopped with"}})
		return
	}
	p, err := m.provider(m.record(n).Node.Spec)
	if err != nil {
		return // bringUp tells about it
	}
	if pauser, ok := p.(Pauser); ok {
		m.startMachine(n, pauser)
	}
}

// resume takes the room for a stopped node in the budget, if there is any.
func (m *Manager) resume(n *node) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.o.Pool()
	all, err := m.budgetsLocked(pool, time.Now())
	if err != nil || all.admits(pool, m.pays(pool, n.rec.Node.Spec), 0, nodeHourly(pool, n.rec.Node.Spec, n.rec.Node.Price)-rate(pool, n.rec)) != "" {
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
	// Tier is how large a node it needs. Without a machine of that tier it gets a standard one.
	Tier protocol.TaskTier
	// Suits is set when a smaller host could take the work now, so that only a node with enough cores for its tier is worth the wait.
	Suits bool
}

// waitingWork is when a piece of work last asked for a node, and its tier.
type waitingWork struct {
	at   time.Time
	tier protocol.TaskTier
}

// tierOf is the tier that a node was made for.
func tierOf(spec protocol.CloudNodeSpec) protocol.TaskTier {
	return cmp.Or(spec.Tier, protocol.TierOfCores(protocol.CloudTypeCores(spec.InstanceType)))
}

// Grow asks for a node for work that no host can take, and is repeated while the work waits. Each tier waits for nodes of its own. It reports whether one is on its way, and otherwise why not; an empty reason means that the pool is off.
func (m *Manager) Grow(w Want) (coming bool, why string) {
	pool := m.o.Pool()
	if !pool.Enabled {
		return false, ""
	}
	if w.Provider != "" && len(pool.Providers) > 0 && !slices.Contains(pool.Providers, w.Provider) {
		return false, w.Provider + " is not in cloud_pool.providers"
	}
	w.Tier = cmp.Or(w.Tier, protocol.TaskTierStandard)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, "the daemon is stopping"
	}
	now := time.Now()
	m.waiting[w.Key] = waitingWork{now, w.Tier}
	waiting := 0
	for key, other := range m.waiting {
		if now.Sub(other.at) > waitingFor {
			delete(m.waiting, key)
		} else if other.tier == w.Tier {
			waiting++
		}
	}
	// room is how much of the waiting work the nodes on their way take.
	nodes, room := 0, 0
	expect := func(node protocol.CloudNode) {
		if w.Suits && !w.Tier.Suits(protocol.CloudTypeCores(node.Spec.InstanceType)) {
			return
		}
		nodes++
		if tierOf(node.Spec) == w.Tier {
			room += pool.SessionsOn(node.Spec.InstanceType)
		}
	}
	for _, n := range m.nodes {
		node := n.rec.Node
		if !node.Pool || node.Spec.Exclusive {
			continue
		}
		switch node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			expect(node)
		case protocol.CloudNodeReady:
			if node.ReadyAt != nil && now.Sub(*node.ReadyAt) < settling {
				expect(node)
			}
		}
	}
	// One at a time, so that each sees what the one before it costs.
	if m.growing || room >= waiting {
		return true, ""
	}
	if why := m.growHeld(pool, m.heldLocked(pool, w, now), now); why != "" {
		if w.Suits && nodes == 0 {
			// It goes to the smaller host instead of waiting.
			delete(m.waiting, w.Key)
		}
		return nodes > 0, why
	}
	m.growing = true
	m.wg.Go(func() { m.grow(w, pool) })
	return true, ""
}

// grow creates one node, in the first account that can have it.
func (m *Manager) grow(w Want, pool protocol.CloudPool) {
	for _, a := range m.candidates(pool, w) {
		ref := a.Ref()
		m.mu.RLock()
		now := time.Now()
		held := now.Before(m.growWaits[ref].until)
		machineType, _ := m.typeFor(pool, a, w, now)
		m.mu.RUnlock()
		if held || machineType == "" || !m.signedIn(ref) {
			continue
		}
		why, wait := m.growIn(a, machineType, w)
		if why == "" || m.ctx.Err() != nil {
			break
		}
		m.mu.Lock()
		if held := (growWait{time.Now().Add(wait), why}); onlyForTier(pool, ref, machineType, w.Tier) {
			m.typeWaits[typeKey(ref, machineType)] = held
		} else {
			m.growWaits[ref] = held
		}
		m.mu.Unlock()
		m.o.Logger.Warn("no cloud node for waiting work", "account", ref, "reason", why)
	}
	m.mu.Lock()
	m.growing = false
	m.mu.Unlock()
}

// onlyForTier reports whether an account makes machineType for light or heavy work and not for standard work. When it cannot be had, for whatever reason, the standard machine may still be, for this work and for other.
func onlyForTier(pool protocol.CloudPool, ref, machineType string, tier protocol.TaskTier) bool {
	if tier != protocol.TaskTierLight && tier != protocol.TaskTierHeavy {
		return false
	}
	return !slices.ContainsFunc(pool.Accounts, func(a protocol.CloudPoolAccount) bool { return a.Ref() == ref && a.DefaultType == machineType })
}

// growIn creates a node in one account, or returns why not and how long to leave the account alone.
func (m *Manager) growIn(a protocol.CloudPoolAccount, machineType string, w Want) (why string, wait time.Duration) {
	ctx, cancel := context.WithTimeout(m.ctx, growTimeout)
	defer cancel()
	q, err := m.Quote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: a.Provider, Account: a.Account, Repo: w.Repo, InstanceType: machineType, Tier: w.Tier}})
	switch {
	case err != nil:
		return err.Error(), growBackoff
	case !q.Covered:
		return q.NotCovered, budgetBackoff
	}
	if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true}); err != nil {
		return err.Error(), budgetBackoff
	}
	return "", 0
}

// Newest returns the host of the pool's node that became ready last, or "". It is the best guess at what one more node would be like: an older one may have come from other settings, or have broken since.
func (m *Manager) Newest() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var newest protocol.CloudNode
	for _, n := range m.nodes {
		node := n.rec.Node
		if node.Pool && !node.Spec.Exclusive && node.Phase == protocol.CloudNodeReady && node.ReadyAt != nil && (newest.ReadyAt == nil || node.ReadyAt.After(*newest.ReadyAt)) {
			newest = node
		}
	}
	return newest.HostID
}

// Coming describes the pool's nodes that are not ready yet.
func (m *Manager) Coming() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, n := range m.nodes {
		switch node := n.rec.Node; node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			if node.Pool && !node.Spec.BuildsImage {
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
