//go:build !js

package session

import (
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// dayClock is a clock that a test sets.
type dayClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *dayClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *dayClock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = at
}

type dayBudgetTest struct {
	*Manager
	prov    *turnLimitProvider
	clock   *dayClock
	reached chan bool
	mu      sync.Mutex
	cfg     protocol.DaemonConfig
}

func (b *dayBudgetTest) limit(usd float64) {
	b.mu.Lock()
	b.cfg.AutomationDailyMaxCostUSD = usd
	b.mu.Unlock()
	b.AutomationLimitChanged()
}

func newDayBudgetTest(t *testing.T, usd float64) *dayBudgetTest {
	t.Helper()
	b := &dayBudgetTest{prov: &turnLimitProvider{}, clock: &dayClock{at: time.Date(2026, 12, 28, 22, 0, 0, 0, time.FixedZone("host", 9*3600))}, reached: make(chan bool, 20)}
	b.cfg.AutomationDailyMaxCostUSD = usd
	b.Manager = newLimitTestManager(t, b.prov, protocol.DaemonConfig{})
	b.day.now = b.clock.now
	b.SetLimitConfig(func() protocol.DaemonConfig {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.cfg
	})
	b.SetAutomationSpendListener(func(reached bool) {
		if reached {
			b.reached <- true
		}
	})
	return b
}

// session creates a session that automation starts with prompt, "" for one of the user, and waits for its turn.
func (b *dayBudgetTest) session(t *testing.T, automation, prompt string) string {
	t.Helper()
	req := protocol.CreateSessionRequest{Prompt: prompt}
	if automation != "" {
		req.Config.Labels = map[string]string{protocol.LabelAutomation: automation}
	}
	return createLimitSession(t, b.Manager, req).ID
}

func (b *dayBudgetTest) stop(t *testing.T, id string) *protocol.TurnLimit {
	t.Helper()
	snap, ok := b.Get(id)
	if !ok {
		t.Fatalf("no session %s", id)
	}
	if snap.Limits == nil {
		return nil
	}
	return snap.Limits.Stop
}

func TestAutomationsShareOneBudgetForTheDay(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	first := b.session(t, protocol.AutomationBySchedule, "cost:0.6")
	mine := b.session(t, "", "cost:5")
	b.session(t, protocol.AutomationByBoard, "cost:0.3")
	if s := b.AutomationSpend(); s.Day != "2026-12-28" || s.StoppedUntil != nil || !maps.EqualFunc(s.By, map[string]float64{protocol.AutomationBySchedule: 0.6, protocol.AutomationByBoard: 0.3}, near) {
		t.Fatalf("after two automations and a session of the user: %+v", s)
	}

	// The turn that uses the budget up runs to its end.
	third := b.session(t, protocol.AutomationByBot, "cost:0.5")
	s := b.AutomationSpend()
	midnight := time.Date(2026, 12, 29, 0, 0, 0, 0, b.clock.now().Location())
	if s.StoppedUntil == nil || !s.StoppedUntil.Equal(midnight) || !near(s.SpentUSD, 1.4) || s.Turns != 3 {
		t.Fatalf("used up: %+v", s)
	}
	if b.stop(t, third) != nil {
		t.Fatal("the turn that ended has a stop card, though nothing waits behind it")
	}
	waitFor(t, "the notice", func() bool { return len(b.reached) == 1 })

	// What an automation asks next waits, and what the user asks does not.
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: first, Text: "held", Automation: protocol.AutomationBySchedule})
	held := b.stop(t, first)
	if held == nil || held.Kind != protocol.LimitDay || !held.Holds() || !held.Until.Equal(midnight) || b.prov.lastPrompt() == "held" {
		t.Fatalf("a prompt over the budget: stop %+v, last prompt %q", held, b.prov.lastPrompt())
	}
	if snap, _ := b.Get(first); snap.AttentionRequired && snap.AttentionReason == protocol.AttentionBudget {
		t.Error("each session that waits asks for attention, besides the one notice of the day")
	}
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: first, Text: "from the user"})
	waitFor(t, "the prompt of the user", func() bool { return b.prov.lastPrompt() == "from the user" })
	waitTurnFinished(t, b.Manager, first)
	if snap, _ := b.Get(first); len(snap.QueuedMessages) != 1 || snap.QueuedMessages[0].Text != "held" {
		t.Fatalf("the held prompt is not in the queue: %+v", snap.QueuedMessages)
	}
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: mine, Text: "cost:5"})
	waitTurnFinished(t, b.Manager, mine)
	if got := b.AutomationSpend(); !near(got.SpentUSD, 1.4) {
		t.Fatalf("the work of the user counts: %+v", got)
	}

	// The next day lets it go on, with nothing spent yet.
	b.clock.set(midnight)
	b.AutomationLimitChanged()
	waitFor(t, "the held prompt", func() bool { return b.prov.lastPrompt() == "held" })
	waitTurnFinished(t, b.Manager, first)
	if s := b.AutomationSpend(); s.Day != "2026-12-29" || s.SpentUSD != 0 || s.StoppedUntil != nil || s.Turns != 1 {
		t.Fatalf("the next day: %+v", s)
	}
	if stop := b.stop(t, first); stop != nil {
		t.Fatalf("the stop stays on the next day: %+v", stop)
	}
	if n := len(b.reached); n != 1 {
		t.Fatalf("%d notices, want one", n)
	}
}

func TestRaisingTheBudgetOfTheDayGoesOnAtOnce(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	id := b.session(t, protocol.AutomationByBot, "cost:2")
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: id, Text: "one", Automation: protocol.AutomationByBot})
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: id, Text: "two", Automation: protocol.AutomationByBot})

	stop := b.stop(t, id)
	if stop == nil {
		t.Fatal("not held")
	}
	if _, err := b.SetLimits(protocol.SessionLimitsSetRequest{SessionID: id, StopID: stop.StopID, ContinueOnce: true}, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first prompt after Continue once", func() bool { return b.prov.lastPrompt() == "one" })
	waitTurnFinished(t, b.Manager, id)
	if snap, _ := b.Get(id); len(snap.QueuedMessages) != 1 || b.stop(t, id) == nil {
		t.Fatalf("Continue once let more than one through: %+v", snap.QueuedMessages)
	}

	b.limit(10)
	waitFor(t, "the second prompt after a higher budget", func() bool { return b.prov.lastPrompt() == "two" })
	waitTurnFinished(t, b.Manager, id)
	if s := b.AutomationSpend(); s.StoppedUntil != nil || b.stop(t, id) != nil {
		t.Fatalf("still stopped: %+v", s)
	}

	// Set below what is spent, it stops at once and says nothing: the user sees it.
	n := len(b.reached)
	b.limit(1.5)
	if b.AutomationsStoppedUntil().IsZero() || len(b.reached) != n {
		t.Fatalf("a lower budget: stopped until %v, %d notices", b.AutomationsStoppedUntil(), len(b.reached)-n)
	}
	b.limit(0)
	if !b.AutomationsStoppedUntil().IsZero() {
		t.Fatal("stopped without a budget")
	}
}

func TestSessionsThatAnAutomationStartsShareItsBudget(t *testing.T) {
	b := newDayBudgetTest(t, 0)
	lead := b.session(t, protocol.AutomationBySchedule, "cost:0.1")
	child := createLimitSession(t, b.Manager, protocol.CreateSessionRequest{Prompt: "cost:0.2", CallerSessionID: lead})
	if s := b.AutomationSpend(); !near(s.By[protocol.AutomationBySchedule], 0.3) {
		t.Fatalf("the session it started does not count: %+v", s)
	}
	// Once the user takes the first one over, what it starts is theirs.
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: lead, Text: "cost:1"})
	waitTurnFinished(t, b.Manager, lead)
	if snap, _ := b.Get(lead); snap.Labels[protocol.LabelAutomation] != "" {
		t.Fatalf("labels %v after a message of the user", snap.Labels)
	}
	createLimitSession(t, b.Manager, protocol.CreateSessionRequest{Prompt: "cost:1", CallerSessionID: lead})
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "cost:4", Automation: protocol.AutomationByHand})
	waitTurnFinished(t, b.Manager, child.ID)
	if s := b.AutomationSpend(); !near(s.SpentUSD, 0.3) {
		t.Fatalf("what the user asked for counts: %+v", s)
	}
}

func TestUnknownCostsOfTheDayAreNamed(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	b.session(t, protocol.AutomationBySchedule, "tokens")
	b.session(t, protocol.AutomationByBot, "tokens")
	b.session(t, protocol.AutomationByBot, "cost:0.1")
	s := b.AutomationSpend()
	if s.Turns != 3 || s.UnpricedTurns() != 2 || len(s.Unpriced) != 1 || s.Unpriced[0].Provider != "limit-test" || !near(s.SpentUSD, 0.1) {
		t.Fatalf("got %+v", s)
	}
}

func TestBudgetOfTheDaySurvivesARestart(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	id := b.session(t, protocol.AutomationByBot, "cost:1.5")
	waitFor(t, "the notice", func() bool { return len(b.reached) == 1 })
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: id, Text: "held", Automation: protocol.AutomationByBot})

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	prov := &turnLimitProvider{}
	reg.Register(prov)
	next, err := NewManager(b.store, reg)
	if err != nil {
		t.Fatal(err)
	}
	next.day.now = b.clock.now
	next.SetLimitConfig(func() protocol.DaemonConfig { return b.cfg })
	told := make(chan bool, 5)
	next.SetAutomationSpendListener(func(reached bool) {
		if reached {
			told <- true
		}
	})
	next.WatchAutomationDay(t.Context())
	if s := next.AutomationSpend(); !near(s.SpentUSD, 1.5) || s.StoppedUntil == nil {
		t.Fatalf("after a restart: %+v", s)
	}
	next.noteAutomationCost(protocol.AutomationByBot, 0.1)
	time.Sleep(20 * time.Millisecond)
	if len(told) != 0 || prov.lastPrompt() != "" {
		t.Fatalf("after a restart: %d notices, prompt %q", len(told), prov.lastPrompt())
	}
	b.clock.set(b.clock.now().Add(3 * time.Hour))
	next.AutomationLimitChanged()
	waitFor(t, "the held prompt on the next day", func() bool { return prov.lastPrompt() == "held" })
	waitTurnFinished(t, next, id)
}

// The counter of a provider goes on over turns, and the worker of a turn that outlived its daemon tells what it cost from the start again.
func TestCostOfATurnThatOutlivesItsDaemon(t *testing.T) {
	usd := func(total float64) protocol.SessionUsage {
		return protocol.SessionUsage{InputTokens: 10, TotalCostUSD: total}
	}
	for name, saved := range map[string]float64{"after its first report": 10.2, "after its second report": 10.6, "before it reported anything": 10} {
		t.Run(name, func(t *testing.T) {
			b := newDayBudgetTest(t, 100)
			usage := usd(saved)
			snap, err := b.store.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: b.prov.ID(), Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: new(time.Now().Add(-time.Minute)), CostBeforeTurn: new(10.0), Usage: &usage, Labels: map[string]string{protocol.LabelAutomation: protocol.AutomationByBot}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.store.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "turn-1", Text: "long work"}); err != nil {
				t.Fatal(err)
			}
			b.noteAutomationCost(protocol.AutomationByBot, saved-10)
			b.endAutomationTurn(protocol.AutomationByBot, "", "", false)

			host := survivingTurn{turnID: "turn-1", end: make(chan struct{}), told: []protocol.SessionUsage{usd(10.2), usd(10.6), usd(10.8)}}
			host.res.Usage = &host.told[2]
			reg := providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host)
			reg.Register(&turnLimitProvider{})
			next, err := NewManager(b.store, reg)
			if err != nil {
				t.Fatal(err)
			}
			next.day.now = b.clock.now
			next.SetLimitConfig(func() protocol.DaemonConfig {
				return protocol.DaemonConfig{AutomationDailyMaxCostUSD: 100, TurnMaxCostUSD: 5}
			})
			next.ReattachSessions()
			close(host.end)
			done := waitSession(t, next, snap.ID, func(s protocol.SessionSnapshot) bool { return s.Status != protocol.SessionStatusRunning })
			if done.Status != protocol.SessionStatusIdle || done.Work == nil || !near(done.Work.Last.CostUSD, 0.8) || done.CostBeforeTurn != nil {
				t.Errorf("the turn of $0.80 left %s, work %+v, before %v", done.Status, done.Work, done.CostBeforeTurn)
			}
			if s := next.AutomationSpend(); !near(s.SpentUSD, 0.8) {
				t.Errorf("the day has $%.2f of the $0.80 that the turn cost", s.SpentUSD)
			}
			if notices, stops := limitRows(t, next, snap.ID); len(notices)+len(stops) != 0 {
				t.Errorf("a turn of $0.80 met a limit of $5: %+v %+v", notices, stops)
			}
		})
	}
}

// A provider whose counter starts again with each process has told nothing of the turn yet when the daemon is replaced, so the saved value is that of the turns before.
func TestARestartedCounterReachesTheBudgetAfterAReattach(t *testing.T) {
	b := newDayBudgetTest(t, 100)
	snap, err := b.store.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: b.prov.ID(), Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: new(time.Now().Add(-time.Minute)), CostBeforeTurn: new(10.0), Usage: &protocol.SessionUsage{InputTokens: 10, TotalCostUSD: 10}, Labels: map[string]string{protocol.LabelAutomation: protocol.AutomationByBot}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "turn-1", Text: "long work"}); err != nil {
		t.Fatal(err)
	}
	host := survivingTurn{turnID: "turn-1", end: make(chan struct{}), told: []protocol.SessionUsage{{InputTokens: 10, TotalCostUSD: 0.5}, {InputTokens: 10, TotalCostUSD: 0.8}}}
	host.res.Usage = &host.told[1]
	reg := providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host)
	reg.Register(&turnLimitProvider{})
	next, err := NewManager(b.store, reg)
	if err != nil {
		t.Fatal(err)
	}
	next.day.now = b.clock.now
	next.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{AutomationDailyMaxCostUSD: 100} })
	next.ReattachSessions()
	close(host.end)
	waitSession(t, next, snap.ID, func(s protocol.SessionSnapshot) bool { return s.Status != protocol.SessionStatusRunning })
	if s := next.AutomationSpend(); !near(s.SpentUSD, 0.8) {
		t.Errorf("the day has $%.2f of the $0.80 that the turn cost", s.SpentUSD)
	}
}

func TestASessionKnowsWhatItCostBeforeItsTurn(t *testing.T) {
	b := newDayBudgetTest(t, 100)
	id := b.session(t, "", "cost:1.5")
	waitTurnFinished(t, b.Manager, id)
	if s, _ := b.Get(id); s.CostBeforeTurn != nil {
		t.Errorf("no turn runs, but one began at $%.2f", *s.CostBeforeTurn)
	}
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: id, Text: "hang"})
	s := waitSession(t, b.Manager, id, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusRunning })
	if s.CostBeforeTurn == nil || !near(*s.CostBeforeTurn, 1.5) {
		t.Errorf("the running turn began at %v, want $1.50", s.CostBeforeTurn)
	}
	if err := b.Abort(id); err != nil {
		t.Fatal(err)
	}
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

// The lead of a session that waits for tomorrow hears that it waits, and later how it ended.
func TestLeadsFollowASessionThatWaitsForTomorrow(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	lead := b.session(t, "", "hello")
	child := createLimitSession(t, b.Manager, protocol.CreateSessionRequest{Prompt: "cost:0.1", CallerSessionID: lead, NotifyOnFinish: true, Config: protocol.SessionConfig{Labels: map[string]string{protocol.LabelAutomation: protocol.AutomationBySchedule}}})
	reports := func() []protocol.TimelineRow { return toolRows(t, b.Manager, lead, "session_finished") }
	waitFor(t, "the first report", func() bool { return len(reports()) == 1 })

	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "cost:2,2,2,2", Automation: protocol.AutomationBySchedule, SourceSessionID: lead, NotifyOnFinish: true})
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "cost:0", Automation: protocol.AutomationBySchedule, ActiveTurnBehavior: protocol.ActiveTurnQueue})
	waitFor(t, "the report that it waits", func() bool { return len(reports()) == 2 })
	if out := reports()[1].Item.Detail.Output; !strings.Contains(out, "goes on by itself at") {
		t.Fatalf("while it waits, the lead hears %q", out)
	}
	if n := len(b.FinishSubscriptions(lead)); n != 1 {
		t.Fatalf("%d subscriptions while it waits", n)
	}
	b.limit(10)
	waitFor(t, "the report of its end", func() bool { return len(reports()) == 3 })
	if out := reports()[2].Item.Detail.Output; !strings.Contains(out, "finished") || strings.Contains(out, "goes on by itself") {
		t.Fatalf("at its end the lead hears %q", out)
	}
	waitFor(t, "the subscription to end", func() bool { return len(b.FinishSubscriptions(lead)) == 0 })
}

// The next day starts nothing in a session that was archived meanwhile. What waits there goes on when it comes back.
func TestTheNextDayLeavesArchivedSessionsAlone(t *testing.T) {
	b := newDayBudgetTest(t, 1)
	id := b.session(t, protocol.AutomationByBot, "cost:1.5")
	send(t, b.Manager, protocol.SendSessionMessageRequest{SessionID: id, Text: "held", Automation: protocol.AutomationByBot})
	if _, err := b.Archive(id, true); err != nil {
		t.Fatal(err)
	}
	b.clock.set(b.clock.now().Add(3 * time.Hour))
	b.AutomationLimitChanged()
	if snap, _ := b.Get(id); len(snap.QueuedMessages) != 1 || snap.Status == protocol.SessionStatusRunning || b.stop(t, id) == nil {
		t.Fatalf("an archived session went on: status %s, queue %d, stop %+v", snap.Status, len(snap.QueuedMessages), b.stop(t, id))
	}
	if _, err := b.Archive(id, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the held prompt", func() bool { return b.prov.lastPrompt() == "held" })
	waitTurnFinished(t, b.Manager, id)
}
