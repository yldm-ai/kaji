//go:build !js

package session

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The budget of the day for automations (automation_daily_max_cost_usd): what schedules, boards and bots start by themselves shares one amount of money for each day of the host. Once it is used up, a turn at work goes on to its end, and no other one of an automation begins before the next day.

// daySaveEvery is how often the sum is written down while turns are at work; the end of each turn writes it as well.
const daySaveEvery = 10 * time.Second

// automationDay is what one day of the host cost, as it is stored.
type automationDay struct {
	By       map[string]float64       `json:"by,omitempty"`
	Turns    int                      `json:"turns,omitempty"`
	Unpriced []protocol.UnpricedTurns `json:"unpriced,omitempty"`
	// Told is the limit whose end the user was told of, so that a restart does not tell it again.
	Told float64 `json:"told,omitempty"`
}

func (d automationDay) spent() float64 {
	sum := 0.0
	for _, usd := range d.By {
		sum += usd
	}
	return sum
}

// plus is d with what later adds to it.
func (d automationDay) plus(later automationDay) automationDay {
	if d.By == nil {
		d.By = map[string]float64{}
	}
	for automation, usd := range later.By {
		d.By[automation] += usd
	}
	d.Turns += later.Turns
	for _, u := range later.Unpriced {
		d.addUnpriced(u)
	}
	if later.Told != 0 {
		d.Told = later.Told
	}
	return d
}

func (d *automationDay) addUnpriced(u protocol.UnpricedTurns) {
	if i := slices.IndexFunc(d.Unpriced, func(have protocol.UnpricedTurns) bool { return have.Provider == u.Provider && have.Model == u.Model }); i >= 0 {
		d.Unpriced[i].Turns += u.Turns
		return
	}
	d.Unpriced = append(d.Unpriced, u)
}

// dayBudget keeps the sum of the current day. The zero value is ready to use. Its lock may be taken while a session is locked, and never the other way round.
type dayBudget struct {
	mu sync.Mutex
	// now is the time where the host is; tests replace it.
	now   func() time.Time
	day   string
	sum   automationDay
	saved time.Time
	dirty bool
	// unread is set while what is stored of the day could not be read. sum is then what came since, and is not written over it.
	unread  bool
	changed func(reached bool)
	// telling is set while a change waits to be told, so that the many small costs of running turns are told together.
	telling bool
}

// tellSpendAfter is how long a change of what was spent waits for others.
const tellSpendAfter = time.Second

// tellLocked tells who listens of a change, at once when the budget was reached. The caller holds b.mu.
func (b *dayBudget) tellLocked(reached bool) {
	switch {
	case b.changed == nil:
	case reached:
		go b.changed(true)
	case !b.telling:
		b.telling = true
		time.AfterFunc(tellSpendAfter, func() {
			b.mu.Lock()
			b.telling = false
			fn := b.changed
			b.mu.Unlock()
			if fn != nil {
				fn(false)
			}
		})
	}
}

func (b *dayBudget) time() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now().In(cronwake.Zone())
}

// SetAutomationSpendListener sets who hears of every change of AutomationSpend, in a goroutine of its own. reached is true once for each limit of a day, when it is used up.
func (m *Manager) SetAutomationSpendListener(fn func(reached bool)) {
	m.day.mu.Lock()
	defer m.day.mu.Unlock()
	m.day.changed = fn
}

// AutomationSpend is what automations spent today, and until when they stop.
func (m *Manager) AutomationSpend() protocol.AutomationSpend {
	limit := m.limitConfig().AutomationDailyMaxCostUSD
	m.day.mu.Lock()
	defer m.day.mu.Unlock()
	return m.spendLocked(limit)
}

// AutomationsStoppedUntil is when automations may begin again, zero while they may now.
func (m *Manager) AutomationsStoppedUntil() time.Time {
	if until := m.AutomationSpend().StoppedUntil; until != nil {
		return *until
	}
	return time.Time{}
}

// budgetLook is how often AwaitAutomations looks whether the budget of the day is there again.
const budgetLook = 2 * time.Second

// AwaitAutomations returns once automations may start work. It fails when ctx ends or stop is closed before.
func (m *Manager) AwaitAutomations(ctx context.Context, stop <-chan struct{}) error {
	if m.AutomationsStoppedUntil().IsZero() {
		return ctx.Err()
	}
	tick := time.NewTicker(budgetLook)
	defer tick.Stop()
	for !m.AutomationsStoppedUntil().IsZero() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stop:
			return context.Canceled
		case <-tick.C:
		}
	}
	return nil
}

// spendLocked turns to the day it is now and describes it. The caller holds m.day.mu.
func (m *Manager) spendLocked(limit float64) protocol.AutomationSpend {
	b := &m.day
	now := b.time()
	if day := now.Format(time.DateOnly); day != b.day {
		m.saveDayLocked()
		b.day, b.sum, b.unread = day, automationDay{}, true
	}
	m.readDayLocked()
	s := protocol.AutomationSpend{Day: b.day, LimitUSD: limit, SpentUSD: b.sum.spent(), By: maps.Clone(b.sum.By), Turns: b.sum.Turns, Unpriced: slices.Clone(b.sum.Unpriced)}
	if limit > 0 && s.SpentUSD >= limit {
		s.StoppedUntil = new(protocol.DayEnd(now).UTC())
	}
	return s
}

// readDayLocked adds what is stored of the day to the sum, unless that is done, and reports whether the sum is all of it.
func (m *Manager) readDayLocked() bool {
	b := &m.day
	if !b.unread {
		return true
	}
	var stored automationDay
	if err := m.store.AutomationDay(b.day, &stored); err != nil {
		slog.Warn("reading what automations spent today failed", "err", err)
		var (
			syntax   *json.SyntaxError
			field    *json.UnmarshalTypeError
			v2Syntax *jsontext.SyntacticError
			v2Field  *jsonv2.SemanticError
		)
		if !errors.As(err, &syntax) && !errors.As(err, &field) && !errors.As(err, &v2Syntax) && !errors.As(err, &v2Field) {
			return false
		}
		// A record that does not parse stays like that. What could be read of it counts.
	}
	b.sum, b.unread = stored.plus(b.sum), false
	return true
}

func (m *Manager) saveDayLocked() {
	b := &m.day
	if !b.dirty || !m.readDayLocked() {
		return
	}
	if err := m.store.SaveAutomationDay(b.day, b.sum); err != nil {
		slog.Warn("recording what automations spent today failed", "err", err)
		return
	}
	b.dirty, b.saved = false, time.Now()
}

// changeDay applies change to the sum of today and tells who listens.
func (m *Manager) changeDay(change func(*automationDay), save bool) {
	limit := m.limitConfig().AutomationDailyMaxCostUSD
	b := &m.day
	b.mu.Lock()
	m.spendLocked(limit)
	change(&b.sum)
	b.dirty = true
	spend := m.spendLocked(limit)
	reached := spend.StoppedUntil != nil && b.sum.Told != limit
	if reached {
		b.sum.Told = limit
	}
	if save || reached || time.Since(b.saved) >= daySaveEvery {
		m.saveDayLocked()
	}
	b.tellLocked(reached)
	b.mu.Unlock()
}

// noteAutomationCost adds what a turn of automation cost since it was last asked.
func (m *Manager) noteAutomationCost(automation string, usd float64) {
	if automation == "" || usd <= 0 {
		return
	}
	m.changeDay(func(d *automationDay) {
		if d.By == nil {
			d.By = map[string]float64{}
		}
		d.By[automation] += usd
	}, false)
}

// endAutomationTurn counts a turn of automation that ended; unknown means that not all of its cost is known.
func (m *Manager) endAutomationTurn(automation, provider, model string, unknown bool) {
	if automation == "" {
		return
	}
	m.changeDay(func(d *automationDay) {
		d.Turns++
		if unknown {
			d.addUnpriced(protocol.UnpricedTurns{Provider: provider, Model: model, Turns: 1})
		}
	}, true)
}

// holdLocked returns what keeps a prompt of automation ("" for one of the user) from starting a turn: a limit of the session, or the used-up budget of the day. The caller holds la.mu.
func (m *Manager) holdLocked(la *liveSession, cfg protocol.DaemonConfig, automation string) *protocol.TurnLimit {
	if held := la.limitHoldLocked(cfg); held != nil {
		return held
	}
	if automation == "" || cfg.AutomationDailyMaxCostUSD <= 0 || la.limits.waive == protocol.LimitDay {
		return nil
	}
	m.day.mu.Lock()
	spend := m.spendLocked(cfg.AutomationDailyMaxCostUSD)
	m.day.mu.Unlock()
	if spend.StoppedUntil == nil {
		return nil
	}
	return &protocol.TurnLimit{Kind: protocol.LimitDay, Measure: protocol.LimitMeasureUSD, Limit: spend.LimitUSD, Used: spend.SpentUSD, Until: *spend.StoppedUntil}
}

// automationBehind returns the automation that the sender of a message from another session works for now. The caller holds no session.
func (m *Manager) automationBehind(src *protocol.SessionMessageSource) string {
	if src == nil || src.Kind != protocol.SessionMessageKindMessage || src.SessionID == "" {
		return ""
	}
	snap, _ := m.Get(src.SessionID)
	return snap.Labels[protocol.LabelAutomation]
}

// automationOfLocked returns the automation that a prompt belongs to, "" when it is the user's. asked is SendSessionMessageRequest.Automation and behind automationBehind. The caller holds la.mu.
func (la *liveSession) automationOfLocked(src *protocol.SessionMessageSource, sentFor, asked, behind string) string {
	switch {
	case asked == protocol.AutomationByHand:
		return ""
	case asked != "":
		return asked
	case src != nil && src.Kind == protocol.SessionMessageKindMessage:
		return behind
	case src == nil && sentFor == "":
		return ""
	}
	// Reports, goals and whatever else the daemon sends go on with the work the session does.
	return la.snap.Labels[protocol.LabelAutomation]
}

// queuedAutomationLocked is automationOfLocked for a prompt that waits in the queue. The caller holds la.mu.
func (la *liveSession) queuedAutomationLocked(q protocol.QueuedMessage) string {
	return la.automationOfLocked(q.Source, q.SentFor, q.Automation, "")
}

// startedAutomation is the automation that a session started by another one works for.
func (m *Manager) startedAutomation(req protocol.CreateSessionRequest, startedBy string) string {
	if a := req.Config.Labels[protocol.LabelAutomation]; a != "" || startedBy == "" {
		return a
	}
	snap, _ := m.Get(startedBy)
	return snap.Labels[protocol.LabelAutomation]
}

// WatchAutomationDay lets the automations that wait for the next day go on when it begins, until ctx ends. It returns at once.
func (m *Manager) WatchAutomationDay(ctx context.Context) {
	last := m.AutomationSpend()
	if last.StoppedUntil == nil {
		// The day may have changed, or the limit was raised, while no daemon ran.
		go m.resumeAutomations()
	}
	go cronwake.Watch(ctx, func(time.Time, bool) {
		spend := m.AutomationSpend()
		if spend.Day == last.Day {
			last = spend
			return
		}
		last = spend
		m.AutomationLimitChanged()
	})
}

// AutomationLimitChanged looks at the budget again after its limit or the day changed.
func (m *Manager) AutomationLimitChanged() {
	limit := m.limitConfig().AutomationDailyMaxCostUSD
	m.day.mu.Lock()
	spend := m.spendLocked(limit)
	if spend.StoppedUntil != nil && m.day.sum.Told != limit {
		// Who sets a limit below what is spent already sees it stop.
		m.day.sum.Told, m.day.dirty = limit, true
		m.saveDayLocked()
	}
	fn := m.day.changed
	m.day.mu.Unlock()
	if fn != nil {
		go fn(false)
	}
	if spend.StoppedUntil == nil {
		m.resumeAutomations()
	}
}

// resumeAutomations starts what waited in the sessions for the budget of the day.
func (m *Manager) resumeAutomations() {
	m.mu.RLock()
	sessions := slices.Collect(maps.Values(m.sessions))
	m.mu.RUnlock()
	for _, la := range sessions {
		m.resumeAutomation(la)
	}
}

// resumeAutomation starts what waited in la for the budget of the day. An archived session goes on waiting until it comes back (resumeUnarchived).
func (m *Manager) resumeAutomation(la *liveSession) {
	la.mu.Lock()
	l := la.snap.Limits
	if la.deleted || la.snap.Archived || l == nil || l.Stop == nil || l.Stop.Kind != protocol.LimitDay {
		la.mu.Unlock()
		return
	}
	next := *l
	next.Stop = nil
	la.snap.Limits = &next
	saved, err := m.saveLocked(la)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		slog.Warn("letting a session go on after the budget of the day failed", "session", saved.ID, "err", err)
		return
	}
	m.broadcastUpdate(saved)
	if m.stops.has(saved.ID) {
		// It waits for the user.
		return
	}
	if err := m.resumeAfterLimit(saved.ID, "", false); err != nil {
		slog.Warn("going on after the budget of the day failed", "session", saved.ID, "err", err)
	}
}
