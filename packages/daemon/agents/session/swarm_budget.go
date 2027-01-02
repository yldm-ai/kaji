//go:build !js

package session

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The workers of a swarm share one budget of money and time. When it is used up the swarm ends: tasks without a worker are dropped, workers are stopped where they are, and the lead hears of all in the usual message. A swarm that the user ends goes the same way. See .agents/notes/implemented/feature/2026-12-26-a-swarm-has-a-budget.md.

const (
	// swarmBudgetCheck is how often a swarm at work is measured against its budget.
	swarmBudgetCheck = 5 * time.Second
	// swarmWorkedSave is how much more time a swarm worked before that is saved, which is what a crash may lose.
	swarmWorkedSave = time.Minute
	// swarmStopPatience is how long a worker may take to stop, or its host to be reached, before the swarm ends without it.
	swarmStopPatience = 2 * time.Minute
)

// SetSwarmBudgetClock changes how often budgets are checked and how long a minute of them is, for tests.
func (m *Manager) SetSwarmBudgetClock(check, minute time.Duration) {
	m.orch.mu.Lock()
	m.orch.budgetCheck, m.orch.budgetMinute = check, minute
	m.orch.mu.Unlock()
}

// swarmStop returns the limit that ended a swarm and when, nil while it goes on.
func (m *Manager) swarmStop(swarmID string) (*protocol.TurnLimit, time.Time) {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	sw := m.orch.swarms[swarmID]
	if sw.Stop == nil || sw.StoppedAt == nil {
		return nil, time.Time{}
	}
	return sw.Stop, *sw.StoppedAt
}

// swarmWithSubs returns a swarm with its tasks. Sessions are looked at afterwards, since their locks come before that of the orchestration.
func (m *Manager) swarmWithSubs(swarmID string) (sw store.Swarm, subs []store.FinishSubscription, ok bool) {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	sw, ok = m.orch.swarms[swarmID]
	if !ok {
		return sw, nil, false
	}
	for _, sub := range m.orch.subs {
		if sub.GroupID == swarmID {
			subs = append(subs, sub)
		}
	}
	return sw, subs, true
}

// sessionCost is what a session of this daemon cost so far, the running turn included. unknown says that nobody knows what some of it cost, which usd leaves out.
func (m *Manager) sessionCost(sessionID string) (usd float64, unknown, ok bool) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return 0, false, false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	usd, unknown = la.usage.spend.cost, la.usage.spend.costUnknown
	if l := la.snap.Limits; l != nil {
		usd += l.CostUsedUSD
		unknown = unknown || l.CostUnknown
	}
	return usd, unknown, true
}

// remoteCost is what a worker on another host cost, from what that host says of it. Its running turn shows only in the provider's own counter, which may start over with the provider's process.
func remoteCost(child protocol.SessionSnapshot) (usd float64, unknown bool) {
	if child.Limits != nil {
		usd, unknown = child.Limits.CostUsedUSD, child.Limits.CostUnknown
	}
	if child.Usage != nil {
		usd, unknown = max(usd, child.Usage.TotalCostUSD), unknown || child.Usage.CostUnknown
	}
	return usd, unknown
}

// workerCost is what the worker of a task cost when it ends.
func (m *Manager) workerCost(sub store.FinishSubscription, child protocol.SessionSnapshot) (usd float64, unknown bool) {
	if sub.Remote != nil {
		usd, unknown = remoteCost(child)
		return max(sub.CostUSD, usd), sub.CostUnknown || unknown
	}
	if usd, unknown, ok := m.sessionCost(sub.ChildSessionID); ok {
		return usd, unknown
	}
	return remoteCost(child)
}

func (m *Manager) swarmBudget(sw store.Swarm, subs []store.FinishSubscription) protocol.SwarmBudget {
	m.orch.mu.RLock()
	minute := orDefault(m.orch.budgetMinute, time.Minute)
	m.orch.mu.RUnlock()
	cfg := m.limitConfig()
	b := protocol.SwarmBudget{MaxCostUSD: cfg.SwarmCostCap(), MaxMinutes: cfg.SwarmMinuteCap(), Minutes: float64(sw.Worked) / float64(minute), Stop: sw.Stop}
	if sw.MaxCostUSD > 0 {
		b.MaxCostUSD = min(b.MaxCostUSD, sw.MaxCostUSD)
	}
	if sw.MaxMinutes > 0 {
		b.MaxMinutes = min(b.MaxMinutes, sw.MaxMinutes)
	}
	for _, sub := range subs {
		b.CostUSD += sub.EarlierCostUSD
		b.CostUnknown = b.CostUnknown || sub.CostUnknown
		if live, unknown, ok := m.sessionCost(sub.ChildSessionID); ok && sub.Remote == nil && !sub.Done {
			b.CostUSD += live
			b.CostUnknown = b.CostUnknown || unknown
		} else {
			b.CostUSD += sub.CostUSD
		}
	}
	return b
}

// SwarmBudget returns what a swarm used of its budget.
func (m *Manager) SwarmBudget(swarmID string) protocol.SwarmBudget {
	sw, subs, _ := m.swarmWithSubs(swarmID)
	return m.swarmBudget(sw, subs)
}

// watchSwarmBudget counts the time a swarm works and stops it at its budget, until it is over.
func (m *Manager) watchSwarmBudget(swarmID string) {
	last := wallNow()
	var saved time.Duration
	for {
		m.orch.mu.RLock()
		check := orDefault(m.orch.budgetCheck, swarmBudgetCheck)
		m.orch.mu.RUnlock()
		time.Sleep(check)
		_, subs, ok := m.swarmWithSubs(swarmID)
		if !ok {
			return
		}
		now := wallNow()
		passed := now.Sub(last)
		last = now
		// A longer pause means that the computer slept.
		if passed > 0 && passed <= check+turnStallSuspendGap && slices.ContainsFunc(subs, m.swarmWorkerWorks) {
			m.orch.mu.Lock()
			if sw, ok := m.orch.swarms[swarmID]; ok {
				sw.Worked += passed
				m.orch.swarms[swarmID] = sw
				if sw.Worked-saved >= swarmWorkedSave {
					saved = sw.Worked
					_ = m.store.SaveSwarm(sw)
				}
			}
			m.orch.mu.Unlock()
		}
		m.CheckSwarmBudget(swarmID)
	}
}

// SaveSwarmTime saves how long every swarm worked so far. The daemon calls it before it closes the store, so that only a crash loses time.
func (m *Manager) SaveSwarmTime() {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	for _, sw := range m.orch.swarms {
		if sw.Worked > 0 {
			_ = m.store.SaveSwarm(sw)
		}
	}
}

// swarmWorkerWorks reports whether a task has a worker that does not wait for the user. What one on another host waits for is not known here.
func (m *Manager) swarmWorkerWorks(sub store.FinishSubscription) bool {
	if sub.Done || sub.Queued != nil {
		return false
	}
	la, ok := m.lookup(sub.ChildSessionID)
	return sub.Remote != nil || (ok && !limitPaused(la))
}

// CheckSwarmBudget ends a swarm that used up its budget, and reports whether it has ended that way. Every further call stops the workers that had just started or gone on.
func (m *Manager) CheckSwarmBudget(swarmID string) bool {
	sw, subs, ok := m.swarmWithSubs(swarmID)
	if !ok || !slices.ContainsFunc(subs, func(s store.FinishSubscription) bool { return !s.Done }) {
		return false
	}
	if sw.Stop == nil {
		b := m.swarmBudget(sw, subs)
		stop := protocol.TurnLimit{StopID: newStopID()}
		switch {
		case b.CostUSD >= b.MaxCostUSD:
			stop.Kind, stop.Measure, stop.Limit, stop.Used = protocol.LimitSwarmCost, protocol.LimitMeasureUSD, b.MaxCostUSD, b.CostUSD
		case b.Minutes >= float64(b.MaxMinutes):
			stop.Kind, stop.Measure, stop.Limit, stop.Used = protocol.LimitSwarmTime, protocol.LimitMeasureMinutes, float64(b.MaxMinutes), b.Minutes
		default:
			return false
		}
		var first, known bool
		if sw, first, known = m.markSwarmStopped(swarmID, stop); !known {
			return false
		}
		if first {
			m.broadcastSwarm(protocol.SwarmEvent{At: *sw.StoppedAt, SwarmID: swarmID, CallerSessionID: sw.CallerSessionID}, &stop)
		}
		if lead, ok := m.lookup(sw.CallerSessionID); ok && first {
			m.recordLimitRow(lead, limitStopItem(stop))
		}
	}
	for _, sub := range subs {
		switch {
		case sub.Done || (sub.Queued != nil && sub.Queued.Starting):
			// One that is just starting is stopped by the next look.
		case sub.Queued != nil:
			m.dropForBudget(sub, sw.Stop)
		case sub.Remote == nil:
			m.stopSwarmWorker(sub, *sw.Stop, *sw.StoppedAt)
		}
		// watchRemote stops the workers on other hosts.
	}
	return true
}

// markSwarmStopped notes what ends a swarm. first is false when something else had ended it before.
func (m *Manager) markSwarmStopped(swarmID string, stop protocol.TurnLimit) (sw store.Swarm, first, known bool) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sw, known = m.orch.swarms[swarmID]
	if first = known && sw.Stop == nil; first {
		sw.Stop, sw.StoppedAt = &stop, new(time.Now().UTC())
		m.orch.swarms[swarmID] = sw
		_ = m.store.SaveSwarm(sw)
	}
	return sw, first, known
}

// EndSwarm ends a swarm for the user, as its budget would: tasks without a worker are dropped, workers are stopped where they are, and the lead hears what is done. A swarm that is already ending goes on with that.
func (m *Manager) EndSwarm(swarmID string) error {
	_, subs, ok := m.swarmWithSubs(swarmID)
	if !ok || !slices.ContainsFunc(subs, func(s store.FinishSubscription) bool { return !s.Done }) {
		return ErrSwarmOver
	}
	sw, first, known := m.markSwarmStopped(swarmID, protocol.TurnLimit{StopID: newStopID(), Kind: protocol.LimitSwarmEnded})
	if !known {
		return ErrSwarmOver
	}
	if first {
		m.swarmEdited(sw)
	}
	m.CheckSwarmBudget(swarmID)
	if hosts := m.remoteSessions(); first && hosts != nil {
		// watchRemote asks each host too, but only once the question it holds open there is answered.
		for _, sub := range subs {
			if r := sub.Remote; r != nil && !sub.Done && sub.Queued == nil {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), remoteWait)
					defer cancel()
					_ = hosts.Call(ctx, r.ServerID, protocol.MsgAbortSessionReq, protocol.SessionAbortRequest{SessionID: r.SessionID}, nil)
				}()
			}
		}
	}
	return nil
}

// swarmStopReason says why a swarm ended before its work was done.
func swarmStopReason(stop *protocol.TurnLimit) string {
	if stop.Kind == protocol.LimitSwarmEnded {
		return "the user ended the swarm"
	}
	return "the swarm used up its budget"
}

// budgetNotice is what the lead hears of a worker that was stopped with its swarm.
func budgetNotice(stop *protocol.TurnLimit) finishNotice {
	return finishNotice{reason: "was stopped: " + swarmStopReason(stop), event: protocol.SessionNotificationFinished, budget: stop}
}

// dropForBudget ends a task that waits for its worker to start or to go on.
func (m *Manager) dropForBudget(sub store.FinishSubscription, stop *protocol.TurnLimit) {
	n := budgetNotice(stop)
	child, ok := m.Get(sub.ChildSessionID)
	if !ok {
		child = protocol.SessionSnapshot{ID: sub.ChildSessionID, Title: sub.Queued.Title}
	}
	if !sub.Queued.Resume {
		n.reason = "was not started: " + swarmStopReason(stop)
	}
	if sub.Remote == nil {
		m.endSubscription(sub, child, n, "")
		return
	}
	key := "budget/" + sub.ID
	m.orch.mu.Lock()
	ending := m.orch.following[key]
	m.orch.following[key] = true
	m.orch.mu.Unlock()
	if ending {
		return
	}
	go func() {
		n.work = m.bringBack(*sub.Remote, sub.Branch)
		m.endSubscription(sub, child, n, "")
		m.orch.mu.Lock()
		delete(m.orch.following, key)
		m.orch.mu.Unlock()
	}()
}

// stopSwarmWorker stops a worker of this daemon with everything it started, as its host does with one elsewhere. The end of its turn then ends its task. A worker between two turns, which waits for a lock or for subagents of its own, ends at once.
func (m *Manager) stopSwarmWorker(sub store.FinishSubscription, stop protocol.TurnLimit, at time.Time) {
	la, ok := m.lookup(sub.ChildSessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	snap, between := la.snap, la.handover != nil
	la.mu.Unlock()
	m.holdStopped(snap.ID, nil)
	if _, err := m.stopStarted(snap.ID, snap.ID, "", map[string]bool{snap.ID: true}); err != nil {
		log.Printf("session %s: stop what it started for its swarm: %v", snap.ID, err)
	}
	if snap.ActiveTurnID != "" && stop.Kind == protocol.LimitSwarmEnded {
		// The same as if the user had stopped each worker, which leaves no limit in its conversation.
		_ = m.Abort(snap.ID)
		return
	}
	if snap.ActiveTurnID != "" {
		m.limits.mu.Lock()
		r := m.limits.runs[snap.ID]
		stops := r != nil && r.turnID == snap.ActiveTurnID && !r.stopping
		if stops {
			r.stopping = true
		}
		m.limits.mu.Unlock()
		if stops {
			stop.TurnID = snap.ActiveTurnID
			go m.stopTurnForLimit(la, r, stop, orDefault(m.limits.grace, turnStallAbortGrace))
		}
		return
	}
	if between || snap.Status == protocol.SessionStatusRunning || snap.Status == protocol.SessionStatusInitializing || (sub.FollowingSince == nil && time.Since(at) < swarmStopPatience) {
		// Its next turn is about to start, or the end of its last one about to be reported.
		return
	}
	m.endSubscription(sub, snap, budgetNotice(&stop), "")
	_ = m.StopRuntime(snap.ID)
}

// swarmLimitKey is the setting that a swarm's stop comes from.
func swarmLimitKey(stop *protocol.TurnLimit) string {
	if stop.Kind == protocol.LimitSwarmTime {
		return "swarm_max_minutes"
	}
	return "swarm_max_cost_usd"
}
