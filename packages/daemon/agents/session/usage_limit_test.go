//go:build !js

package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClassifyUsageLimit(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	future := now.Add(3 * time.Hour)
	later := now.Add(5 * time.Hour)
	windows := []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 100, ResetAt: future.Format(time.RFC3339)},
		{ID: "weekly", UsedPercent: 100, ResetAt: later.Format(time.RFC3339)},
		{ID: "other", UsedPercent: 40, ResetAt: now.Add(9 * time.Hour).Format(time.RFC3339)},
	}
	auckland, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	inAuckland := now.In(auckland)
	nextAuckland := time.Date(inAuckland.Year(), inAuckland.Month(), inAuckland.Day(), 1, 20, 0, 0, auckland)
	if !nextAuckland.After(now) {
		nextAuckland = nextAuckland.AddDate(0, 0, 1)
	}
	cases := []struct {
		name    string
		err     error
		windows []protocol.UsageMetric
		limited bool
		want    time.Time
	}{
		{name: "not a limit", err: errors.New("claude exited with error: boom")},
		{name: "billing is not a usage limit", err: errors.New("Rate limit: insufficient_quota, top up your credits")},
		{name: "structured reset wins over windows", err: &providers.UsageLimitError{Message: "limit", ResetAt: future}, windows: windows, limited: true, want: future},
		{name: "structured reset already past labels only", err: &providers.UsageLimitError{Message: "You've hit your limit · resets 9am", ResetAt: now.Add(-time.Minute)}, windows: windows, limited: true},
		{name: "exhausted windows wait for the latest", err: &providers.UsageLimitError{Message: "Codex usage limit reached"}, windows: windows, limited: true, want: later},
		{name: "window beats text", err: errors.New("You've hit your limit · resets 11am"), windows: windows[:1], limited: true, want: future},
		{name: "claude clock with zone", err: errors.New("You've hit your limit · resets 1:20am (Pacific/Auckland)"), limited: true, want: nextAuckland},
		{name: "codex clock local", err: errors.New("You've hit your usage limit. Try again at 3:05 PM."), limited: true, want: time.Date(2026, 12, 3, 15, 5, 0, 0, time.UTC)},
		{name: "clock earlier today means tomorrow", err: errors.New("You've hit your limit · resets 9am"), limited: true, want: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)},
		{name: "codex dated clock", err: errors.New("You've hit your usage limit. Try again at Dec 5th, 2026 3:05 PM."), limited: true, want: time.Date(2026, 12, 5, 15, 5, 0, 0, time.UTC)},
		{name: "relative minutes", err: errors.New("Usage limit reached. Try again in ~25 min"), limited: true, want: now.Add(25 * time.Minute)},
		{name: "relative days hours minutes", err: errors.New("You've hit your usage limit. Upgrade to Pro or try again in 4 days 23 hours 59 minutes."), limited: true, want: now.Add(4*24*time.Hour + 23*time.Hour + 59*time.Minute)},
		{name: "iso timestamp", err: errors.New("usage_limit_reached: resets_at 2026-12-03T12:30:00Z"), limited: true, want: time.Date(2026, 12, 3, 12, 30, 0, 0, time.UTC)},
		{name: "labeled epoch", err: errors.New("Claude AI usage limit reached|resetsAt 1796308200"), limited: true, want: time.Unix(1796308200, 0).UTC()},
		{name: "no reliable time", err: errors.New("429 Too Many Requests"), limited: true},
		{name: "expired window is ignored", err: errors.New("usage limit reached"), windows: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 100, ResetAt: now.Add(-time.Hour).Format(time.RFC3339)}}, limited: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, limited := classifyUsageLimit(c.err, c.windows, now)
			if limited != c.limited {
				t.Fatalf("limited = %v, want %v", limited, c.limited)
			}
			if !got.Equal(c.want) {
				t.Fatalf("reset = %v, want %v", got, c.want)
			}
		})
	}
}

// The weekly limit of one model says nothing about a session on another one.
func TestUsageLimitIgnoresTheWindowsOfOtherModels(t *testing.T) {
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	soon, later := now.Add(2*time.Hour), now.Add(90*time.Hour)
	windows := []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 100, ResetAt: soon.Format(time.RFC3339)},
		{ID: "weekly_opus", UsedPercent: 100, ResetAt: later.Format(time.RFC3339), Model: "opus"},
	}
	for model, want := range map[string]time.Time{"claude-sonnet-5": soon, "": soon, "claude-Opus-5-6": later} {
		if got, limited := classifyUsageLimit(&providers.UsageLimitError{Message: "limit"}, windowsOfModel(windows, model), now); !limited || !got.Equal(want) {
			t.Errorf("%q waits until %v, want %v", model, got, want)
		}
	}
}

// limitProvider fails its first turns on an account usage limit and records every prompt it receives.
type limitProvider struct {
	providers.Provider
	mu      sync.Mutex
	prompts []string
	// failures is how many turns still fail; resetAt is the structured reset each failure reports. With resetIn the first failure sets resetAt that far ahead, so that a slow start of the turn cannot use the time up.
	failures int
	resetAt  time.Time
	resetIn  time.Duration
	output   bool
}

func (*limitProvider) ID() string { return "limit-test" }

func (p *limitProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.Provider.Snapshot(ctx)
	s.Provider = "limit-test"
	return s
}

func (p *limitProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	fail, output := p.failures > 0, p.output
	if fail {
		p.failures--
		if p.resetIn > 0 && p.resetAt.IsZero() {
			p.resetAt = time.Now().Add(p.resetIn)
		}
	}
	resetAt := p.resetAt
	p.mu.Unlock()
	if fail {
		if output {
			sink.OnAssistantDelta("half done")
		}
		return providers.TurnResult{}, &providers.UsageLimitError{Message: "You've hit your limit", ResetAt: resetAt}
	}
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done"}, nil
}

func (p *limitProvider) received() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.prompts...)
}

func newLimitManager(t *testing.T, st *store.Store, p *limitProvider) *Manager {
	t.Helper()
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func useResumeGrace(t *testing.T, d time.Duration) {
	t.Helper()
	prev := usageResumeGrace
	usageResumeGrace = d
	t.Cleanup(func() { usageResumeGrace = prev })
}

func waitSession(t *testing.T, mgr *Manager, id string, ok func(protocol.SessionSnapshot) bool) protocol.SessionSnapshot {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		snap, _ := mgr.Get(id)
		if ok(snap) {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("session never reached the expected state: %+v", snap)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func limited(s protocol.SessionSnapshot) bool {
	return s.Status == protocol.SessionStatusError && s.UsageLimit != nil
}

func createLimited(t *testing.T, mgr *Manager, prompt string) protocol.SessionSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return waitSession(t, mgr, ag.ID, limited)
}

func TestUsageLimitContinuesAtResetWithActivityRow(t *testing.T) {
	useResumeGrace(t, 20*time.Millisecond)
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, output: true, resetIn: 400 * time.Millisecond}
	mgr := newLimitManager(t, st, p)

	snap := createLimited(t, mgr, "Refactor the parser")
	lim := snap.UsageLimit
	if !lim.AutoResume || lim.ResetAt == nil || lim.Mode != protocol.UsageResumeContinue || lim.RunID == "" {
		t.Fatalf("unexpected usage limit %+v", lim)
	}
	if protocol.SessionStateBucket(snap) != protocol.BucketWaitingReset {
		t.Fatalf("bucket = %q, want waiting_reset", protocol.SessionStateBucket(snap))
	}
	if _, waiting := mgr.PendingResume(snap.ID); !waiting {
		t.Fatal("PendingResume must report the armed continuation")
	}

	done := waitSession(t, mgr, snap.ID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusIdle && s.UsageLimit == nil
	})
	if got := p.received(); len(got) != 2 || got[1] != usageResumeContinuePrompt {
		t.Fatalf("prompts = %q, want the continue prompt second", got)
	}
	rows, _, err := st.FetchTimelineTail(done.ID, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	var users, resumed int
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineUserMessage:
			users++
		case protocol.TimelineUsageResumed:
			resumed++
			if r.Item.ByUser {
				t.Error("the row says that the user continued the turn")
			}
		}
	}
	if users != 1 || resumed != 1 {
		t.Fatalf("timeline has %d user rows and %d resumed rows, want 1 and 1", users, resumed)
	}
}

func TestUsageLimitResendsZeroOutputTurn(t *testing.T) {
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetAt: time.Now().Add(time.Hour)}
	mgr := newLimitManager(t, st, p)

	snap := createLimited(t, mgr, "Write the migration")
	if snap.UsageLimit.Mode != protocol.UsageResumeResend {
		t.Fatalf("mode = %q, want resend", snap.UsageLimit.Mode)
	}
	if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: snap.ID, RunID: "turn-stale", ResumeNow: true}); err == nil {
		t.Fatal("a stale run must be refused")
	}
	if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: snap.ID, RunID: snap.UsageLimit.RunID, ResumeNow: true}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, snap.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
	if got := p.received(); len(got) != 2 || got[1] != "Write the migration" {
		t.Fatalf("prompts = %q, want the original prompt resent", got)
	}
	rows, _, err := st.FetchTimelineTail(snap.ID, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rows, func(r protocol.TimelineRow) bool {
		return r.Item.Type == protocol.TimelineUsageResumed && r.Item.ByUser
	}) {
		t.Fatal("no row says that the user continued the turn")
	}
}

func TestUsageLimitRearmsAfterRestart(t *testing.T) {
	useResumeGrace(t, 20*time.Millisecond)
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetIn: 400 * time.Millisecond}
	first := newLimitManager(t, st, p)
	snap := createLimited(t, first, "Ship it")
	// The first daemon goes away before the reset; its timer must not be the one that continues the turn.
	first.mu.RLock()
	la := first.sessions[snap.ID]
	first.mu.RUnlock()
	la.mu.Lock()
	la.usage.settle(false)
	la.mu.Unlock()
	_ = st.Close()

	st2, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	p2 := &limitProvider{Provider: providers.NewMockProvider()}
	second := newLimitManager(t, st2, p2)
	reloaded, _ := second.Get(snap.ID)
	if !reloaded.UsageLimit.WaitingForReset() {
		t.Fatalf("the persisted limit lost its continuation: %+v", reloaded.UsageLimit)
	}
	waitSession(t, second, snap.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
	if got := p2.received(); len(got) != 1 || got[0] != "Ship it" {
		t.Fatalf("prompts after restart = %q, want the original prompt", got)
	}
}

func TestUsageLimitCanceledByUserSend(t *testing.T) {
	useResumeGrace(t, 20*time.Millisecond)
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetIn: 300 * time.Millisecond}
	mgr := newLimitManager(t, st, p)
	snap := createLimited(t, mgr, "First prompt")

	waited := make(chan bool, 1)
	go func() { waited <- mgr.WaitForResume(context.Background(), snap.ID) }()
	time.Sleep(20 * time.Millisecond)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: "Something else"}); err != nil {
		t.Fatal(err)
	}
	if fired := <-waited; fired {
		t.Fatal("a user message must cancel the continuation, not fire it")
	}
	waitSession(t, mgr, snap.ID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusIdle && s.UsageLimit == nil
	})
	time.Sleep(500 * time.Millisecond)
	if got := p.received(); len(got) != 2 || got[1] != "Something else" {
		t.Fatalf("prompts = %q, want no continuation after the user's message", got)
	}
}

func TestUsageLimitCancelKeepsLabel(t *testing.T) {
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetAt: time.Now().Add(time.Hour)}
	mgr := newLimitManager(t, st, p)
	snap := createLimited(t, mgr, "Prompt")

	off := false
	got, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: snap.ID, AutoResume: &off})
	if err != nil {
		t.Fatal(err)
	}
	if got.UsageLimit == nil || got.UsageLimit.AutoResume || got.UsageLimit.ResetAt == nil {
		t.Fatalf("cancel must keep the label and reset time: %+v", got.UsageLimit)
	}
	if protocol.SessionStateBucket(got) == protocol.BucketWaitingReset {
		t.Fatal("a canceled continuation is no longer waiting")
	}
	on := true
	if got, err = mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: snap.ID, AutoResume: &on}); err != nil || !got.UsageLimit.WaitingForReset() {
		t.Fatalf("re-arm failed: %v %+v", err, got.UsageLimit)
	}
	if err := mgr.Abort(snap.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := mgr.Get(snap.ID); got.UsageLimit.WaitingForReset() {
		t.Fatal("stopping the session must cancel the continuation")
	}
}

func TestUsageLimitDoesNotLoopOnRepeatedWindow(t *testing.T) {
	useResumeGrace(t, 20*time.Millisecond)
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	// When the continuation fires, the provider still reports the window it already waited for, now in the past.
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 2, resetIn: 400 * time.Millisecond}
	mgr := newLimitManager(t, st, p)
	snap := createLimited(t, mgr, "Prompt")
	firstRun := snap.UsageLimit.RunID

	again := waitSession(t, mgr, snap.ID, func(s protocol.SessionSnapshot) bool { return limited(s) && s.UsageLimit.RunID != firstRun })
	if again.UsageLimit.AutoResume || again.UsageLimit.ResetAt != nil {
		t.Fatalf("an expired window must label the failure without arming: %+v", again.UsageLimit)
	}
	if got := p.received(); len(got) != 2 {
		t.Fatalf("prompts = %q, want exactly one continuation", got)
	}
}

func TestUsageLimitKeysLoopGuardByResetTime(t *testing.T) {
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	mgr := newLimitManager(t, st, &limitProvider{Provider: providers.NewMockProvider()})
	la := &liveSession{snap: protocol.SessionSnapshot{Provider: "limit-test"}}
	now := time.Now()
	resetAt := now.Add(time.Hour).Truncate(time.Second)
	la.usage.lastFired = resetAt
	lim := mgr.usageLimitInputs().classifyLocked(la, "turn-2", &providers.UsageLimitError{Message: "limit", ResetAt: resetAt}, now)
	if lim == nil || lim.AutoResume || lim.ResetAt == nil {
		t.Fatalf("a failure reporting the window that already fired must not arm again: %+v", lim)
	}
	mgr.SetUsageLimitAutoResume(func() bool { return false })
	lim = mgr.usageLimitInputs().classifyLocked(la, "turn-3", &providers.UsageLimitError{Message: "limit", ResetAt: resetAt.Add(time.Hour)}, now)
	if lim == nil || lim.AutoResume {
		t.Fatalf("the daemon setting must decide the default: %+v", lim)
	}
	if lim := mgr.usageLimitInputs().classifyLocked(la, "turn-4", errors.New("compile error"), now); lim != nil {
		t.Fatalf("an ordinary failure is not a usage limit: %+v", lim)
	}
}

func TestUsageLimitClearedByReload(t *testing.T) {
	useResumeGrace(t, 20*time.Millisecond)
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetIn: 400 * time.Millisecond}
	mgr := newLimitManager(t, st, p)
	snap := createLimited(t, mgr, "Prompt")

	reloaded, _, err := mgr.Reload(context.Background(), snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UsageLimit != nil {
		t.Fatalf("reload settles the failed turn and must drop its usage limit: %+v", reloaded.UsageLimit)
	}
	if _, waiting := mgr.PendingResume(snap.ID); waiting {
		t.Fatal("no continuation may stay armed after a reload")
	}
	time.Sleep(500 * time.Millisecond)
	if got := p.received(); len(got) != 1 {
		t.Fatalf("prompts = %q, want no continuation after the reload", got)
	}
}

// A timer stands still while the machine sleeps, so the clock decides when the reset has passed.
func TestUsageLimitContinuesSoonAfterASleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetAt: time.Now().Add(5 * time.Hour)}
		mgr := newLimitManager(t, st, p)
		ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}, Prompt: "Prompt"})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		la, _ := mgr.lookup(ag.ID)
		la.mu.Lock()
		if !la.snap.UsageLimit.WaitingForReset() {
			t.Fatalf("limit = %+v", la.snap.UsageLimit)
		}
		// To a daemon that wakes up after the reset, it looks as if the reset had moved into the past.
		lim := *la.snap.UsageLimit
		lim.ResetAt = new(time.Now().Add(-time.Hour))
		la.snap.UsageLimit = &lim
		la.mu.Unlock()
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := p.received(); len(got) != 2 {
			t.Fatalf("prompts = %q, want the continuation within a minute", got)
		}
	})
}

// A limit that a turn reaches after somebody chose another model for the session is recorded only when the chosen one has reached it too. Waiting for the other would keep the session from working for hours, and what it waits for is not its limit.
func TestAModelChosenDuringATurnHasItsOwnLimit(t *testing.T) {
	soon, later := time.Now().Add(2*time.Hour).UTC().Truncate(time.Second), time.Now().Add(90*time.Hour).UTC().Truncate(time.Second)
	shared := protocol.UsageMetric{ID: "five_hour", UsedPercent: 100, ResetAt: soon.Format(time.RFC3339)}
	opus := protocol.UsageMetric{ID: "weekly_opus", UsedPercent: 100, ResetAt: later.Format(time.RFC3339), Model: "opus"}
	for _, c := range []struct {
		name            string
		provider, model string
		windows         []protocol.UsageMetric
		want            time.Time
	}{
		{name: "nothing chosen", windows: []protocol.UsageMetric{opus}, want: later},
		{name: "a model outside of the window", model: "sonnet", windows: []protocol.UsageMetric{opus}},
		{name: "a model in the same window", model: "sonnet", windows: []protocol.UsageMetric{shared, opus}, want: soon},
		{name: "windows nobody knows", model: "sonnet", want: later},
		{name: "another provider", provider: "demo", windows: []protocol.UsageMetric{shared}},
	} {
		t.Run(c.name, func(t *testing.T) {
			mgr, sp, _ := newOrchestrationManager(t)
			mgr.SetUsageWindows(func(provider string) []protocol.UsageMetric {
				if provider != "scripted" {
					return nil
				}
				return c.windows
			})
			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Model: "opus"}})
			if err != nil {
				t.Fatal(err)
			}
			sp.gate(ag.ID)
			sp.failWith(ag.ID, &providers.UsageLimitError{Message: "You've hit your limit", ResetAt: later})
			if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "work"}); err != nil {
				t.Fatal(err)
			}
			<-sp.started
			if c.provider != "" || c.model != "" {
				if _, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Provider: c.provider, Model: c.model}); err != nil {
					t.Fatal(err)
				}
			}
			sp.release(ag.ID)
			s := waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusError })
			switch lim := s.UsageLimit; {
			case c.want.IsZero() && lim != nil:
				t.Fatalf("the limit of the model before is recorded: %+v", lim)
			case !c.want.IsZero() && (lim == nil || lim.ResetAt == nil || !lim.ResetAt.Equal(c.want)):
				t.Fatalf("limit = %+v, want a reset at %v", lim, c.want)
			}
		})
	}
}
