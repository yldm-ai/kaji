//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// defaultAccountPoolCooldown is how long a local subscription account is skipped after hitting a rate/usage limit or billing depletion when no future reset timestamp is reported.
const defaultAccountPoolCooldown = 5 * time.Minute

// unknownQuotaScore is the ranking score (equivalent to 50% used) assigned to an account with no recent quota reading.
// Accounts with verified low usage (0..49%) are preferred over unknown accounts, while unknown accounts beat heavily-used ones (51..99%), and unknown accounts rotate fairly by LRU.
const unknownQuotaScore = 50.0

type accountPoolEntryState struct {
	exhaustedUntil time.Time
	reason         string
	lastUsedSeq    uint64
}

// accountPool tracks per-account exhaustion cooldowns and LRU rotation order for local subscription accounts.
type accountPool struct {
	mu      sync.Mutex
	now     func() time.Time
	seq     uint64
	entries map[string]accountPoolEntryState
}

func newAccountPool() accountPool {
	return accountPool{
		now:     time.Now,
		entries: make(map[string]accountPoolEntryState),
	}
}

func (p *accountPool) clockNow() time.Time {
	p.mu.Lock()
	fn := p.now
	p.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (p *accountPool) markUsed(provider string) {
	if provider == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[string]accountPoolEntryState)
	}
	p.seq++
	st := p.entries[provider]
	st.lastUsedSeq = p.seq
	p.entries[provider] = st
}

func (p *accountPool) markHealthy(provider string) {
	if provider == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.entries[provider]
	if !ok {
		return
	}
	st.exhaustedUntil = time.Time{}
	st.reason = ""
	p.entries[provider] = st
}

func (p *accountPool) markExhausted(provider string, until time.Time, reason string) {
	if provider == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[string]accountPoolEntryState)
	}
	nowFn := p.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	if until.IsZero() || !until.After(now) {
		until = now.Add(defaultAccountPoolCooldown)
	}
	st := p.entries[provider]
	if until.After(st.exhaustedUntil) {
		st.exhaustedUntil = until.UTC()
	}
	if reason != "" {
		st.reason = reason
	}
	p.entries[provider] = st
}

func (p *accountPool) entryState(provider string) accountPoolEntryState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entries[provider]
}

// NotifyAccountQuota updates runtime exhaustion state when fresh quota metrics are observed for provider.
// If the observed active windows all show remaining quota (< 100% used), any earlier runtime exhaustion mark is cleared.
func (m *Manager) NotifyAccountQuota(provider string, windows []protocol.UsageMetric) {
	if provider == "" || len(windows) == 0 {
		return
	}
	now := m.pool.clockNow()
	hasActive := false
	for _, w := range windows {
		if !isQuotaWindow(w) {
			continue
		}
		if w.ResetAt != "" {
			if at, err := time.Parse(time.RFC3339, w.ResetAt); err == nil && !at.After(now) {
				continue
			}
		}
		hasActive = true
		if w.UsedPercent >= 100 {
			var resetAt time.Time
			if w.ResetAt != "" {
				if at, err := time.Parse(time.RFC3339, w.ResetAt); err == nil && at.After(now) {
					resetAt = at.UTC()
				}
			}
			m.pool.markExhausted(provider, resetAt, "usage window at 100%")
			return
		}
	}
	if hasActive {
		m.pool.markHealthy(provider)
	}
}

func isQuotaWindow(w protocol.UsageMetric) bool {
	return w.Unit == "" && (w.DurationSeconds > 0 || w.Summary || w.ResetAt != "" || w.UsedPercent > 0)
}

// poolKindOfEntry returns the subscription pool kind ("claude", "codex", "antigravity") for a local subscription account snapshot, or "" for non-pool providers (such as EveryAPI, Magpie, custom API gateways, or other agents).
func poolKindOfEntry(entry protocol.ProviderSnapshotEntry) string {
	if protocol.IsAccountPoolKind(entry.Provider) && entry.Extends == "" {
		return entry.Provider
	}
	if protocol.IsAccountPoolKind(entry.Extends) && strings.TrimSpace(entry.AccountDir) != "" {
		return entry.Extends
	}
	return ""
}

func (m *Manager) poolKindOf(providerID string) string {
	if providerID == "" {
		return ""
	}
	prov, ok := m.getRegistry().Get(providerID)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	return poolKindOfEntry(prov.Snapshot(ctx))
}

type accountQuotaState struct {
	usedPercent   float64
	hasQuota      bool
	exhausted     bool
	resetAt       time.Time
	cooldownUntil time.Time
	reason        string
}

func (m *Manager) accountQuota(providerID, model string, now time.Time) accountQuotaState {
	var state accountQuotaState
	m.mu.RLock()
	usageWindows := m.usageWindows
	m.mu.RUnlock()
	if usageWindows != nil {
		windows := windowsOfModel(usageWindows(providerID), model)
		for _, w := range windows {
			if !isQuotaWindow(w) {
				continue
			}
			var resetAt time.Time
			if w.ResetAt != "" {
				if at, err := time.Parse(time.RFC3339, w.ResetAt); err == nil {
					if !at.After(now) {
						// Stale window that has already rolled over.
						continue
					}
					resetAt = at.UTC()
				}
			}
			state.hasQuota = true
			if w.UsedPercent > state.usedPercent {
				state.usedPercent = w.UsedPercent
			}
			if w.UsedPercent >= 100 {
				state.exhausted = true
				if resetAt.After(state.resetAt) {
					state.resetAt = resetAt
				}
			}
		}
	}
	st := m.pool.entryState(providerID)
	if st.exhaustedUntil.After(now) {
		state.exhausted = true
		state.cooldownUntil = st.exhaustedUntil
		state.reason = st.reason
		if st.exhaustedUntil.After(state.resetAt) {
			state.resetAt = st.exhaustedUntil
		}
	}
	return state
}

type rankedPoolAccount struct {
	entry protocol.ProviderSnapshotEntry
	quota accountQuotaState
	seq   uint64
}

func (a rankedPoolAccount) score() float64 {
	if a.quota.hasQuota {
		return a.quota.usedPercent
	}
	return unknownQuotaScore
}

func compareRankedPoolAccounts(kind string) func(a, b rankedPoolAccount) int {
	return func(a, b rankedPoolAccount) int {
		if c := cmp.Compare(a.score(), b.score()); c != 0 {
			return c
		}
		if c := cmp.Compare(a.seq, b.seq); c != 0 {
			return c
		}
		if a.entry.Provider == kind && b.entry.Provider != kind {
			return -1
		}
		if b.entry.Provider == kind && a.entry.Provider != kind {
			return 1
		}
		return cmp.Compare(a.entry.Provider, b.entry.Provider)
	}
}

func (m *Manager) localPoolEntries(kind string) ([]protocol.ProviderSnapshotEntry, map[string]protocol.ProviderSnapshotEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	snaps := m.getRegistry().Snapshots(ctx)
	byID := make(map[string]protocol.ProviderSnapshotEntry, len(snaps))
	var local []protocol.ProviderSnapshotEntry
	for _, s := range snaps {
		byID[s.Provider] = s
		if poolKindOfEntry(s) == kind {
			local = append(local, s)
		}
	}
	slices.SortFunc(local, func(a, b protocol.ProviderSnapshotEntry) int {
		if a.Provider == kind && b.Provider != kind {
			return -1
		}
		if b.Provider == kind && a.Provider != kind {
			return 1
		}
		return cmp.Compare(a.Provider, b.Provider)
	})
	return local, byID
}

// selectPoolAccount chooses the best local subscription account for a newly created session when AccountPool is enabled.
// When requested is the pool kind itself ("claude", "codex", "antigravity"), it rotates across all ready, non-exhausted local accounts by remaining quota (and LRU on ties).
// When requested is a specific sub-account, it honors that account while it has quota, and switches to another local account if it is exhausted.
// When an account is exhausted and no other can take the session, it overflows to the matching EveryAPI provider if ready. An account that cannot be used for another reason, such as a missing sign-in, never does.
func (m *Manager) selectPoolAccount(requested, model, mode, thinking string) (providerID, chosenModel, chosenThinking string, overflowed bool) {
	providerID, chosenModel, chosenThinking = requested, model, thinking
	if !m.limitConfig().AccountPool {
		return providerID, chosenModel, chosenThinking, false
	}
	kind := m.poolKindOf(requested)
	if kind == "" {
		return providerID, chosenModel, chosenThinking, false
	}
	now := m.pool.clockNow()
	local, byID := m.localPoolEntries(kind)
	if len(local) == 0 {
		return providerID, chosenModel, chosenThinking, false
	}

	reqEntry, hasReq := byID[requested]
	reqQuota := m.accountQuota(requested, model, now)
	reqUsable := hasReq && reqEntry.Enabled && reqEntry.Status == protocol.ProviderStatusReady && !reqEntry.SignedOut && !reqQuota.exhausted

	// Explicit sub-account choice is honored while it is usable and not exhausted.
	if requested != kind && reqUsable {
		m.pool.markUsed(requested)
		return requested, model, thinking, false
	}
	// Single local account that is healthy: keep it without extra work.
	if len(local) == 1 && reqUsable {
		m.pool.markUsed(requested)
		return requested, model, thinking, false
	}

	snap := protocol.SessionSnapshot{Provider: requested, Model: model, Mode: mode, ThinkingOption: thinking}
	var ranked []rankedPoolAccount
	usedUp := false
	for _, entry := range local {
		if !entry.Enabled || entry.Status != protocol.ProviderStatusReady || entry.SignedOut {
			continue
		}
		if entry.Provider != requested && !keepsMode(entry.Modes, mode) {
			continue
		}
		q := m.accountQuota(entry.Provider, model, now)
		if q.exhausted {
			usedUp = true
			continue
		}
		ranked = append(ranked, rankedPoolAccount{
			entry: entry,
			quota: q,
			seq:   m.pool.entryState(entry.Provider).lastUsedSeq,
		})
	}
	slices.SortFunc(ranked, compareRankedPoolAccounts(kind))
	// An account that offers the chosen model goes before one with more quota that would run its own default.
	for _, candidateModel := range []string{model, ""} {
		for _, account := range ranked {
			if th, ok := m.canTakeOver(protocol.BackupModel{Provider: account.entry.Provider, Model: candidateModel}, snap); ok {
				m.pool.markUsed(account.entry.Provider)
				return account.entry.Provider, candidateModel, th, false
			}
		}
	}
	// EveryAPI is billed by use, so only a used-up account leads there. One that is signed out, missing or turned off shows its own error instead.
	if len(ranked) > 0 || !usedUp {
		return requested, model, thinking, false
	}
	overflow := protocol.OverflowProvider(kind)
	if overflow != "" && overflow != kind {
		if th, ok := m.canTakeOver(protocol.BackupModel{Provider: overflow, Model: model}, snap); ok {
			return overflow, model, th, true
		}
		if th, ok := m.canTakeOver(protocol.BackupModel{Provider: overflow}, snap); ok {
			return overflow, "", th, true
		}
	}
	return requested, model, thinking, false
}

type proactivePoolSwitch struct {
	from      string
	fromModel string
	to        protocol.BackupModel
	thinking  string
	budget    int
	overflow  bool
}

// planProactivePoolSwitch checks whether an existing idle session's current local account is already known exhausted and selects the best replacement in the same pool (or EveryAPI overflow).
func (m *Manager) planProactivePoolSwitch(la *liveSession) *proactivePoolSwitch {
	if !m.limitConfig().AccountPool {
		return nil
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	kind := m.poolKindOf(snap.Provider)
	if kind == "" {
		return nil
	}
	now := m.pool.clockNow()
	if !m.accountQuota(snap.Provider, snap.Model, now).exhausted {
		return nil
	}
	local, _ := m.localPoolEntries(kind)
	var ranked []rankedPoolAccount
	for _, entry := range local {
		if entry.Provider == snap.Provider || !entry.Enabled || entry.Status != protocol.ProviderStatusReady || entry.SignedOut {
			continue
		}
		q := m.accountQuota(entry.Provider, snap.Model, now)
		if q.exhausted {
			continue
		}
		ranked = append(ranked, rankedPoolAccount{
			entry: entry,
			quota: q,
			seq:   m.pool.entryState(entry.Provider).lastUsedSeq,
		})
	}
	slices.SortFunc(ranked, compareRankedPoolAccounts(kind))
	for _, cand := range ranked {
		b := protocol.BackupModel{Provider: cand.entry.Provider, Model: snap.Model}
		if th, ok := m.canTakeOver(b, snap); ok && !m.signedOut(b.Provider) {
			return &proactivePoolSwitch{
				from:      snap.Provider,
				fromModel: snap.Model,
				to:        b,
				thinking:  th,
				budget:    m.handoffBudgetTokens(b.Provider, b.Model),
			}
		}
		bDefault := protocol.BackupModel{Provider: cand.entry.Provider}
		if th, ok := m.canTakeOver(bDefault, snap); ok && !m.signedOut(bDefault.Provider) {
			return &proactivePoolSwitch{
				from:      snap.Provider,
				fromModel: snap.Model,
				to:        bDefault,
				thinking:  th,
				budget:    m.handoffBudgetTokens(bDefault.Provider, bDefault.Model),
			}
		}
	}
	overflow := protocol.OverflowProvider(kind)
	if overflow != "" && overflow != kind && overflow != snap.Provider {
		for _, b := range []protocol.BackupModel{{Provider: overflow, Model: snap.Model}, {Provider: overflow}} {
			if th, ok := m.canTakeOver(b, snap); ok && !m.signedOut(b.Provider) {
				return &proactivePoolSwitch{
					from:      snap.Provider,
					fromModel: snap.Model,
					to:        b,
					thinking:  th,
					budget:    m.handoffBudgetTokens(b.Provider, b.Model),
					overflow:  true,
				}
			}
		}
	}
	return nil
}

// poolBackupCandidates returns ordered mid-turn failover candidates for the subscription pool of originProvider:
// remaining non-exhausted local accounts of the same kind (ranked by remaining quota and LRU), followed by the matching EveryAPI overflow provider.
// It is read-only and never mutates pool state.
func (m *Manager) poolBackupCandidates(originProvider string, snap protocol.SessionSnapshot, tried []protocol.BackupModel) []protocol.BackupModel {
	kind := m.poolKindOf(originProvider)
	if kind == "" {
		return nil
	}
	now := m.pool.clockNow()
	local, _ := m.localPoolEntries(kind)
	var ranked []rankedPoolAccount
	for _, entry := range local {
		if entry.Provider == snap.Provider || providerTried(tried, entry.Provider) {
			continue
		}
		if !entry.Enabled || entry.Status != protocol.ProviderStatusReady || entry.SignedOut {
			continue
		}
		q := m.accountQuota(entry.Provider, snap.Model, now)
		if q.exhausted {
			continue
		}
		ranked = append(ranked, rankedPoolAccount{
			entry: entry,
			quota: q,
			seq:   m.pool.entryState(entry.Provider).lastUsedSeq,
		})
	}
	slices.SortFunc(ranked, compareRankedPoolAccounts(kind))
	out := make([]protocol.BackupModel, 0, len(ranked)+2)
	for _, cand := range ranked {
		out = append(out, protocol.BackupModel{Provider: cand.entry.Provider, Model: snap.Model})
	}
	overflow := protocol.OverflowProvider(kind)
	if overflow != "" && overflow != kind && overflow != snap.Provider && !providerTried(tried, overflow) {
		if snap.Model != "" {
			out = append(out, protocol.BackupModel{Provider: overflow, Model: snap.Model})
		}
		out = append(out, protocol.BackupModel{Provider: overflow})
	}
	return out
}

// hasPoolAlternative reports whether another ready, non-exhausted local account or EveryAPI overflow exists for snap's pool.
func (m *Manager) hasPoolAlternative(snap protocol.SessionSnapshot) bool {
	if !m.limitConfig().AccountPool {
		return false
	}
	cands := m.poolBackupCandidates(snap.Provider, snap, nil)
	for _, b := range cands {
		if _, ok := m.canTakeOver(b, snap); ok {
			return true
		}
	}
	return false
}

// recordAccountPoolOutcome updates per-account exhaustion state once a turn settles in finishTurn.
func (m *Manager) recordAccountPoolOutcome(la *liveSession, turnID string, turnErr error) {
	in := m.usageLimitInputs()
	la.mu.Lock()
	if la.snap.ActiveTurnID != turnID || la.stalledTurnID == turnID {
		la.mu.Unlock()
		return
	}
	provider, model, windows := la.snap.Provider, la.snap.Model, la.usage.windows
	la.mu.Unlock()

	if m.poolKindOf(provider) == "" {
		return
	}
	if turnErr == nil {
		m.pool.markHealthy(provider)
		return
	}
	if errors.Is(turnErr, context.Canceled) || errors.Is(turnErr, providers.ErrTurnDetached) || isContextWindowExceeded(turnErr) || lostSession(turnErr) {
		return
	}
	now := m.pool.clockNow()
	if in.windows != nil {
		windows = mergeUsageWindows(windowsOfModel(in.windows(provider), model), windows)
	}
	resetAt, limited := classifyUsageLimit(turnErr, windows, now)
	billing := isBillingDepletionText(turnErr.Error())
	if limited || billing {
		reason := clip(strings.TrimSpace(turnErr.Error()), turnRetryErrorLimit)
		m.pool.markExhausted(provider, resetAt, reason)
		log.Printf("account pool: marked %s exhausted (reset=%v): %s", provider, resetAt, reason)
	}
}

// PoolStatus returns the current status of the local multi-account subscription pools without exposing any credentials.
func (m *Manager) PoolStatus(kindFilter string) protocol.ProviderPoolStatus {
	enabled := m.limitConfig().AccountPool
	now := m.pool.clockNow()
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	snaps := m.getRegistry().Snapshots(ctx)
	byID := make(map[string]protocol.ProviderSnapshotEntry, len(snaps))
	byKind := make(map[string][]protocol.ProviderSnapshotEntry, len(protocol.AccountPoolKinds))
	for _, s := range snaps {
		byID[s.Provider] = s
		if kind := poolKindOfEntry(s); kind != "" {
			byKind[kind] = append(byKind[kind], s)
		}
	}

	kindFilter = strings.TrimSpace(strings.ToLower(kindFilter))
	pools := make([]protocol.AccountPoolSummary, 0, len(protocol.AccountPoolKinds))
	for _, kind := range protocol.AccountPoolKinds {
		if kindFilter != "" && kindFilter != kind {
			continue
		}
		local := byKind[kind]
		slices.SortFunc(local, func(a, b protocol.ProviderSnapshotEntry) int {
			if a.Provider == kind && b.Provider != kind {
				return -1
			}
			if b.Provider == kind && a.Provider != kind {
				return 1
			}
			return cmp.Compare(a.Provider, b.Provider)
		})

		var ranked []rankedPoolAccount
		entries := make([]protocol.AccountPoolEntry, 0, len(local))
		for _, s := range local {
			q := m.accountQuota(s.Provider, "", now)
			ready := s.Enabled && s.Status == protocol.ProviderStatusReady && !s.SignedOut
			entry := protocol.AccountPoolEntry{
				Provider:    s.Provider,
				Label:       s.Label,
				AccountDir:  s.AccountDir,
				Ready:       ready,
				SignedOut:   s.SignedOut,
				Disabled:    !s.Enabled,
				Exhausted:   q.exhausted,
				HasQuota:    q.hasQuota,
				UsedPercent: q.usedPercent,
				Reason:      q.reason,
			}
			if !q.resetAt.IsZero() {
				at := q.resetAt
				entry.ResetAt = &at
			}
			if !q.cooldownUntil.IsZero() {
				at := q.cooldownUntil
				entry.CooldownUntil = &at
			}
			entries = append(entries, entry)
			if ready && !q.exhausted {
				ranked = append(ranked, rankedPoolAccount{
					entry: s,
					quota: q,
					seq:   m.pool.entryState(s.Provider).lastUsedSeq,
				})
			}
		}

		summary := protocol.AccountPoolSummary{
			Kind:     kind,
			Accounts: entries,
		}
		overflowID := protocol.OverflowProvider(kind)
		if ov, ok := byID[overflowID]; ok && overflowID != kind {
			summary.Overflow = &protocol.AccountPoolOverflow{
				Provider: ov.Provider,
				Ready:    ov.Enabled && ov.Status == protocol.ProviderStatusReady && !ov.SignedOut,
				Disabled: !ov.Enabled,
			}
		}

		if len(ranked) > 0 {
			slices.SortFunc(ranked, compareRankedPoolAccounts(kind))
			active := ranked[0].entry.Provider
			summary.ActiveAccount = active
			for i := range summary.Accounts {
				if summary.Accounts[i].Provider == active {
					summary.Accounts[i].Selected = true
					break
				}
			}
		} else if enabled && summary.Overflow != nil && summary.Overflow.Ready && slices.ContainsFunc(entries, func(e protocol.AccountPoolEntry) bool { return e.Ready && e.Exhausted }) {
			// As for a new session, only a used-up account leads to EveryAPI, not one that is signed out.
			summary.ActiveAccount = summary.Overflow.Provider
			summary.OverflowActive = true
		}

		pools = append(pools, summary)
	}
	return protocol.ProviderPoolStatus{
		Enabled: enabled,
		Pools:   pools,
	}
}
