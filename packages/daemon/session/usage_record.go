//go:build !js

package session

import (
	"cmp"
	"fmt"
	"log/slog"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnSpend is what the running turn or compaction reported so far.
type turnSpend struct {
	tokens protocol.SessionUsage
	cost   float64
	// told is whether the provider told a cost, and costUnknown whether the cost of some of it is not known, which cost then leaves out.
	told, costUnknown bool
}

// recordUsageLocked writes what turn turnID used to the usage history, and notes on the session when its cost is not known, which it reports. done says that the turn ran to its end, so that its provider had told a cost if it ever did. A turn that was stopped or failed counts with what it last reported. It runs before a staged provider switch, so the turn counts for the provider that ran it. Caller holds la.mu.
func (m *Manager) recordUsageLocked(la *liveSession, turnID string, res *providers.TurnResult, done bool) (costUnknown bool) {
	spend, model := la.usage.spend, ""
	la.usage.spend = turnSpend{}
	if res != nil {
		model = res.Model
		if res.Usage != nil {
			spend.tokens = *res.Usage
		}
	}
	u := spend.tokens
	used := u.InputTokens+u.CachedInputTokens+u.OutputTokens > 0
	if done && !spend.told && (used || res == nil || res.Usage == nil) && !la.limits.tellsUnknown || u.CostUnknown {
		spend.costUnknown = true
	}
	if spend.costUnknown {
		limits := protocol.SessionLimits{}
		if la.snap.Limits != nil {
			limits = *la.snap.Limits
		}
		limits.CostUnknown = true
		la.snap.Limits = &limits
	}
	if !used && spend.cost == 0 {
		return spend.costUnknown
	}
	// A turn that was stopped may have cost something as well, which its agent would have told at the end.
	untold := used && !spend.told && !la.limits.tellsUnknown
	m.endAutomationTurn(la.snap.Labels[protocol.LabelAutomation], la.snap.Provider, cmp.Or(model, la.snap.Model), spend.costUnknown || untold)
	err := m.store.SaveUsageRecord(store.UsageRecord{
		TurnID: turnID, SessionID: la.snap.ID, WorkspaceID: la.snap.WorkspaceID,
		Provider: la.snap.Provider, Model: cmp.Or(model, la.snap.Model),
		EndedAt: time.Now(), Usage: spend.tokens, CostUSD: spend.cost, CostUnknown: spend.costUnknown,
	})
	if err != nil {
		slog.Warn("recording the usage of a turn failed", "session", la.snap.ID, "err", err)
	}
	return spend.costUnknown
}

// tellsUnknownCost reports whether the provider says itself when it cannot tell a cost (see providers.CostTeller).
func (m *Manager) tellsUnknownCost(provider string) bool {
	prov, ok := m.getRegistry().Get(provider)
	if !ok {
		return false
	}
	t, ok := prov.(providers.CostTeller)
	return ok && t.TellsUnknownCost()
}

// costUnknownRowLocked is the row that tells the user that the cost limits of the session do not hold, since the cost of its turns is not known; nil when it has no cost limit or was told already. Caller holds la.mu.
func (la *liveSession) costUnknownRowLocked(turnID string, res *providers.TurnResult, cfg protocol.DaemonConfig) *protocol.TimelineItem {
	l, model := la.snap.Limits, la.snap.Model
	if res != nil && res.Model != "" {
		model = res.Model
	}
	about := la.snap.Provider + "\n" + la.snap.Model
	limited := l.TurnCost(cfg) > 0 || l.MaxCost(cfg) > 0 || l != nil && l.Budget != nil && l.Budget.CostUSD > 0
	if !limited || la.limits.unknownTold == about {
		return nil
	}
	la.limits.unknownTold = about
	item := protocol.TimelineItem{Type: protocol.TimelineNotification, TurnID: turnID, Severity: "warning", FromProvider: la.snap.Provider, TurnModel: model, ErrorCode: protocol.ErrorCodeCostUnreported,
		Text: "The cost limits of this session do not hold: its agent does not report what it costs."}
	if la.limits.tellsUnknown {
		item.ErrorCode = protocol.ErrorCodeCostUnpriced
		item.Text = fmt.Sprintf("The cost limits of this session do not hold: it is not known what %s costs. Enter its price in the settings of the agent.", cmp.Or(model, "the model"))
	}
	return &item
}
