//go:build !js

package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type poolTestProvider struct {
	turnLimitProvider
	id         string
	extends    string
	accountDir string
	disabled   bool
	signedOut  bool
	status     protocol.ProviderStatus
	models     []string
	fail       error

	mu   sync.Mutex
	reqs []providers.TurnRequest
}

func (p *poolTestProvider) ID() string { return p.id }

func (p *poolTestProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	st := p.status
	if st == "" {
		st = protocol.ProviderStatusReady
	}
	models := make([]protocol.AgentModelDefinition, 0, max(len(p.models), 1))
	if len(p.models) == 0 {
		models = append(models, protocol.AgentModelDefinition{Provider: p.id, ID: "big", IsDefault: true})
	} else {
		for i, m := range p.models {
			models = append(models, protocol.AgentModelDefinition{Provider: p.id, ID: m, IsDefault: i == 0})
		}
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       p.id,
		Label:          p.id,
		Extends:        p.extends,
		AccountDir:     p.accountDir,
		Status:         st,
		Enabled:        !p.disabled,
		SignedOut:      p.signedOut,
		ModelsComplete: true,
		DefaultModeID:  protocol.SessionModeDefault,
		Modes:          []protocol.SessionMode{{ID: protocol.SessionModeDefault}, {ID: protocol.SessionModeFullAccess}},
		Models:         models,
	}
}

func (p *poolTestProvider) SignedOut(context.Context) bool { return p.signedOut }

func (p *poolTestProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	fail := p.fail
	p.mu.Unlock()
	if fail != nil {
		return providers.TurnResult{}, fail
	}
	sink.OnAssistantDelta("ok from " + p.id)
	return providers.TurnResult{Persistence: &protocol.SessionPersistenceHandle{Provider: p.id, ProviderSessionID: p.id + "-sess"}}, nil
}

func (p *poolTestProvider) setFail(err error) {
	p.mu.Lock()
	p.fail = err
	p.mu.Unlock()
}

func (p *poolTestProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.reqs)
}

func newPoolTestManager(t *testing.T, enabled bool, provs ...providers.Provider) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, provs...)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{
			TurnRetries:      3,
			AccountPool:      enabled,
			ProviderFallback: false,
		}
	})
	return mgr
}

func TestAccountPoolSelectsHighestRemainingQuotaAndRotatesLRU(t *testing.T) {
	c1 := &poolTestProvider{id: "claude"}
	c2 := &poolTestProvider{id: "claude-work", extends: "claude", accountDir: "~/.claude-work"}
	c3 := &poolTestProvider{id: "claude-team", extends: "claude", accountDir: "~/.claude-team"}
	// Gateway profile has no AccountDir and must not join the local subscription pool.
	gw := &poolTestProvider{id: "claude-gateway", extends: "claude"}
	mgr := newPoolTestManager(t, true, c1, c2, c3, gw)

	future := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	quotas := map[string][]protocol.UsageMetric{
		"claude":      {{ID: "five_hour", UsedPercent: 75, ResetAt: future, DurationSeconds: 18000}},
		"claude-work": {{ID: "five_hour", UsedPercent: 20, ResetAt: future, DurationSeconds: 18000}},
		"claude-team": {{ID: "five_hour", UsedPercent: 20, ResetAt: future, DurationSeconds: 18000}},
	}
	mgr.SetUsageWindows(func(p string) []protocol.UsageMetric { return quotas[p] })

	// claude-work and claude-team both have 20% used (< 75% on claude); they should alternate by LRU.
	s1, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if s1.Provider != "claude-team" || s2.Provider != "claude-work" || s3.Provider != "claude-team" {
		t.Fatalf("LRU rotation on tied quota got [%s, %s, %s], want [claude-team, claude-work, claude-team]", s1.Provider, s2.Provider, s3.Provider)
	}

	// Explicit sub-account request is honored while it still has quota.
	sExplicit, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude-work", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if sExplicit.Provider != "claude-work" {
		t.Fatalf("explicit sub-account got %q, want claude-work", sExplicit.Provider)
	}

	// When claude-work hits 100%, explicit request for claude-work switches to claude-team.
	quotas["claude-work"] = []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 100, ResetAt: future, DurationSeconds: 18000}}
	sExhausted, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude-work", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if sExhausted.Provider != "claude-team" {
		t.Fatalf("exhausted explicit sub-account got %q, want claude-team", sExhausted.Provider)
	}

	// Disabled pool always keeps requested provider.
	mgrOff := newPoolTestManager(t, false, c1, c2)
	mgrOff.SetUsageWindows(func(p string) []protocol.UsageMetric { return quotas[p] })
	sOff, err := mgrOff.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if sOff.Provider != "claude" {
		t.Fatalf("AccountPool=false got %q, want claude", sOff.Provider)
	}
}

func TestAccountPoolMidTurnExhaustionSwitchesAccountThenEveryAPI(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		overflow string
	}{
		{"claude", protocol.EveryAPIClaudeProviderID},
		{"codex", protocol.EveryAPICodexProviderID},
		{"antigravity", protocol.EveryAPIAntigravityProviderID},
		{"grok", protocol.EveryAPIGrokProviderID},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			futureReset := time.Now().Add(time.Hour).UTC()
			a1 := &poolTestProvider{
				id:   tc.kind,
				fail: &providers.UsageLimitError{Message: "You've hit your 5-hour limit", ResetAt: futureReset},
			}
			a2 := &poolTestProvider{
				id:         tc.kind + "-work",
				extends:    tc.kind,
				accountDir: "~/." + tc.kind + "-work",
				fail:       errors.New("429 Too Many Requests: rate limit exceeded"),
			}
			ov := &poolTestProvider{
				id:      tc.overflow,
				extends: tc.kind,
				models:  []string{"everyapi-default"},
			}
			mgr := newPoolTestManager(t, true, a1, a2, ov)

			// First test: a2 succeeds when a1 is exhausted.
			a2.setFail(nil)
			s1, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: tc.kind, Model: "big"}})
			if err != nil {
				t.Fatal(err)
			}
			sendAndWait(t, mgr, s1.ID, "first task")
			got1, _ := mgr.Get(s1.ID)
			if got1.Status != protocol.SessionStatusIdle || got1.Provider != a2.id {
				t.Fatalf("after a1 exhausted: status=%s provider=%s err=%q, want idle on %s", got1.Status, got1.Provider, got1.LastError, a2.id)
			}
			if a1.count() != 1 || a2.count() != 1 || ov.count() != 0 {
				t.Fatalf("call counts = (a1=%d a2=%d ov=%d), want (1, 1, 0)", a1.count(), a2.count(), ov.count())
			}

			// Second test: now a2 ALSO hits rate limit -> overflows straight to EveryAPI.
			a2.setFail(errors.New("429 Too Many Requests: rate limit exceeded"))
			sendAndWait(t, mgr, s1.ID, "second task")
			got2, _ := mgr.Get(s1.ID)
			if got2.Status != protocol.SessionStatusIdle || got2.Provider != tc.overflow {
				t.Fatalf("after all local accounts exhausted: status=%s provider=%s err=%q, want idle on %s", got2.Status, got2.Provider, got2.LastError, tc.overflow)
			}
			if ov.count() != 1 {
				t.Fatalf("overflow calls = %d, want 1", ov.count())
			}
		})
	}
}

func TestAccountPoolProactiveSwitchOnNextTurnAndRecovery(t *testing.T) {
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	a1 := &poolTestProvider{id: "codex"}
	a2 := &poolTestProvider{id: "codex-work", extends: "codex", accountDir: "~/.codex-work"}
	ov := &poolTestProvider{id: protocol.EveryAPICodexProviderID, extends: "codex"}
	mgr := newPoolTestManager(t, true, a1, a2, ov)
	mgr.pool.now = func() time.Time { return now }

	s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Provider != "codex" {
		t.Fatalf("initial provider = %q, want codex", s.Provider)
	}
	sendAndWait(t, mgr, s.ID, "turn 1")
	if a1.count() != 1 || a2.count() != 0 {
		t.Fatalf("turn 1 counts = (%d, %d), want (1, 0)", a1.count(), a2.count())
	}

	// Mark codex exhausted externally (e.g. another session hit the limit or usage snapshot reported 100%).
	resetAt := now.Add(30 * time.Minute)
	mgr.NotifyAccountQuota("codex", []protocol.UsageMetric{{
		ID: "five_hour", UsedPercent: 100, ResetAt: resetAt.Format(time.RFC3339), DurationSeconds: 18000,
	}})

	// Turn 2 on the same session proactively switches to codex-work without hitting codex again.
	sendAndWait(t, mgr, s.ID, "turn 2")
	got, _ := mgr.Get(s.ID)
	if got.Status != protocol.SessionStatusIdle || got.Provider != "codex-work" {
		t.Fatalf("turn 2: status=%s provider=%s, want idle on codex-work", got.Status, got.Provider)
	}
	if a1.count() != 1 || a2.count() != 1 {
		t.Fatalf("proactive switch counts = (a1=%d a2=%d), want (1, 1)", a1.count(), a2.count())
	}

	// Once codex's reset window passes (or fresh quota < 100% arrives), codex is eligible again.
	now = resetAt.Add(time.Minute)
	mgr.NotifyAccountQuota("codex", []protocol.UsageMetric{{
		ID: "five_hour", UsedPercent: 5, ResetAt: now.Add(5 * time.Hour).Format(time.RFC3339), DurationSeconds: 18000,
	}})
	status := mgr.PoolStatus("codex")
	if len(status.Pools) != 1 {
		t.Fatalf("pools = %+v", status.Pools)
	}
	for _, entry := range status.Pools[0].Accounts {
		if entry.Provider == "codex" && entry.Exhausted {
			t.Fatalf("codex should have recovered after reset, got %+v", entry)
		}
	}
}

func TestAccountPoolAllExhaustedOnCreateOverflowsToEveryAPI(t *testing.T) {
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour).Format(time.RFC3339)
	a1 := &poolTestProvider{id: "antigravity"}
	a2 := &poolTestProvider{id: "antigravity-work", extends: "antigravity", accountDir: "~/.antigravity-work"}
	ov := &poolTestProvider{id: protocol.EveryAPIAntigravityProviderID, extends: "antigravity"}
	mgr := newPoolTestManager(t, true, a1, a2, ov)
	mgr.pool.now = func() time.Time { return now }
	mgr.SetUsageWindows(func(p string) []protocol.UsageMetric {
		return []protocol.UsageMetric{{ID: "weekly", UsedPercent: 100, ResetAt: future, DurationSeconds: 7 * 86400}}
	})

	s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "antigravity", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Provider != protocol.EveryAPIAntigravityProviderID {
		t.Fatalf("provider = %q, want %s", s.Provider, protocol.EveryAPIAntigravityProviderID)
	}
	if s.Labels[protocol.LabelProviderFallbackFrom] != "antigravity" {
		t.Fatalf("fallback label = %q, want antigravity", s.Labels[protocol.LabelProviderFallbackFrom])
	}

	status := mgr.PoolStatus("antigravity")
	if len(status.Pools) != 1 || !status.Pools[0].OverflowActive || status.Pools[0].ActiveAccount != protocol.EveryAPIAntigravityProviderID {
		t.Fatalf("pool status = %+v, want active EveryAPI overflow", status)
	}
}

// EveryAPI is billed by use: an account that cannot be used for another reason than its quota must say so instead of starting there.
func TestAccountPoolCreateOverflowsOnlyForAUsedUpAccount(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	full := []protocol.UsageMetric{{ID: "weekly", UsedPercent: 100, ResetAt: future, DurationSeconds: 7 * 86400}}
	for _, tc := range []struct {
		name   string
		own    *poolTestProvider
		work   *poolTestProvider
		quotas map[string][]protocol.UsageMetric
		want   string
	}{
		{name: "signed out", own: &poolTestProvider{signedOut: true, status: protocol.ProviderStatusUnavailable}, want: "claude"},
		{name: "signed out but reported ready", own: &poolTestProvider{signedOut: true}, want: "claude"},
		{name: "not installed", own: &poolTestProvider{status: protocol.ProviderStatusUnavailable}, want: "claude"},
		{name: "both signed out", own: &poolTestProvider{signedOut: true}, work: &poolTestProvider{signedOut: true}, want: "claude"},
		{name: "signed out, other account used up", own: &poolTestProvider{signedOut: true}, work: &poolTestProvider{}, quotas: map[string][]protocol.UsageMetric{"claude-work": full}, want: protocol.EveryAPIClaudeProviderID},
		{name: "used up", own: &poolTestProvider{}, quotas: map[string][]protocol.UsageMetric{"claude": full}, want: protocol.EveryAPIClaudeProviderID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.own.id = "claude"
			provs := []providers.Provider{tc.own, &poolTestProvider{id: protocol.EveryAPIClaudeProviderID, extends: "claude"}}
			if tc.work != nil {
				tc.work.id, tc.work.extends, tc.work.accountDir = "claude-work", "claude", "~/.claude-work"
				provs = append(provs, tc.work)
			}
			mgr := newPoolTestManager(t, true, provs...)
			mgr.SetUsageWindows(func(p string) []protocol.UsageMetric { return tc.quotas[p] })
			s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
			if err != nil {
				t.Fatal(err)
			}
			if s.Provider != tc.want {
				t.Fatalf("provider = %q, want %q", s.Provider, tc.want)
			}
			if pool := mgr.PoolStatus("claude").Pools[0]; pool.OverflowActive != (tc.want == protocol.EveryAPIClaudeProviderID) {
				t.Errorf("the status says that the overflow is active: %v, but a new session starts on %s", pool.OverflowActive, s.Provider)
			}
		})
	}
}

func TestAccountPoolKeepsTheChosenModel(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	quotas := map[string][]protocol.UsageMetric{
		"claude":      {{ID: "five_hour", UsedPercent: 75, ResetAt: future, DurationSeconds: 18000}},
		"claude-work": {{ID: "five_hour", UsedPercent: 20, ResetAt: future, DurationSeconds: 18000}},
	}
	mgr := newPoolTestManager(t, true,
		&poolTestProvider{id: "claude", models: []string{"small", "big"}},
		&poolTestProvider{id: "claude-work", extends: "claude", accountDir: "~/.claude-work", models: []string{"small"}})
	mgr.SetUsageWindows(func(p string) []protocol.UsageMetric { return quotas[p] })
	for model, want := range map[string]string{"big": "claude", "small": "claude-work"} {
		s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: model}})
		if err != nil {
			t.Fatal(err)
		}
		if s.Provider != want || s.Model != model {
			t.Errorf("%s started as %s/%s, want %s/%s", model, s.Provider, s.Model, want, model)
		}
	}
}

// A session whose account is used up goes on with its model on the account that offers it, between turns and during one, before it takes the default model of one with more quota.
func TestAccountPoolSwitchKeepsTheChosenModel(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	window := func(used float64) []protocol.UsageMetric {
		return []protocol.UsageMetric{{ID: "five_hour", UsedPercent: used, ResetAt: future, DurationSeconds: 18000}}
	}
	for _, duringATurn := range []bool{false, true} {
		own := &poolTestProvider{id: "claude", models: []string{"small", "big"}}
		if duringATurn {
			own.fail = errors.New("You've hit your session limit")
		}
		mgr := newPoolTestManager(t, true, own,
			&poolTestProvider{id: "claude-most", extends: "claude", accountDir: "~/.claude-most", models: []string{"small"}},
			&poolTestProvider{id: "claude-same", extends: "claude", accountDir: "~/.claude-same", models: []string{"small", "big"}})
		quotas := map[string][]protocol.UsageMetric{"claude": window(1), "claude-most": window(10), "claude-same": window(60)}
		mgr.SetUsageWindows(func(p string) []protocol.UsageMetric { return quotas[p] })
		s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
		if err != nil {
			t.Fatal(err)
		}
		if s.Provider != "claude" {
			t.Fatalf("started on %s, want claude", s.Provider)
		}
		if !duringATurn {
			mgr.NotifyAccountQuota("claude", window(100))
			quotas["claude"] = window(100)
		}
		sendAndWait(t, mgr, s.ID, "go on")
		if got, _ := mgr.Get(s.ID); got.Provider != "claude-same" || got.Model != "big" {
			t.Errorf("during a turn %v: went on as %s/%s, want claude-same/big", duringATurn, got.Provider, got.Model)
		}
	}
}

func TestAccountPoolStatusExcludesNonPoolProfiles(t *testing.T) {
	c1 := &poolTestProvider{id: "claude"}
	c2 := &poolTestProvider{id: "claude-work", extends: "claude", accountDir: "~/.claude-work"}
	gw := &poolTestProvider{id: "claude-gateway", extends: "claude"}
	ov := &poolTestProvider{id: protocol.EveryAPIClaudeProviderID, extends: "claude"}
	mgr := newPoolTestManager(t, true, c1, c2, gw, ov)

	status := mgr.PoolStatus("claude")
	if !status.Enabled || len(status.Pools) != 1 {
		t.Fatalf("status = %+v", status)
	}
	var ids []string
	for _, a := range status.Pools[0].Accounts {
		ids = append(ids, a.Provider)
	}
	if !slices.Equal(ids, []string{"claude", "claude-work"}) {
		t.Fatalf("pool accounts = %v, want [claude claude-work]", ids)
	}
	if status.Pools[0].Overflow == nil || status.Pools[0].Overflow.Provider != protocol.EveryAPIClaudeProviderID || !status.Pools[0].Overflow.Ready {
		t.Fatalf("overflow = %+v, want ready everyapi-claude", status.Pools[0].Overflow)
	}
}

// A subscription that still has quota is never left for another account or for the service that is billed by use.
func TestAccountPoolKeepsAnAccountThatIsNotUsedUp(t *testing.T) {
	for name, text := range map[string]string{
		"connection": "dial tcp 192.0.2.1:443: connect: connection refused",
		"overloaded": "API Error: 529 overloaded_error: Overloaded",
		"sign-in":    "Invalid API key · Please run /login",
		"throttled":  "API Error: Server is temporarily limiting requests (not your usage limit) · This request would exceed your account's rate limit. Please try again later.",
	} {
		t.Run(name, func(t *testing.T) {
			own := &poolTestProvider{id: "claude", fail: errors.New(text)}
			work := &poolTestProvider{id: "claude-work", extends: "claude", accountDir: "~/.claude-work"}
			overflow := &poolTestProvider{id: protocol.EveryAPIClaudeProviderID, extends: "claude"}
			mgr := newPoolTestManager(t, true, own, work, overflow)
			s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
			if err != nil {
				t.Fatal(err)
			}
			sendAndWait(t, mgr, s.ID, "task")
			got, _ := mgr.Get(s.ID)
			if got.Provider != "claude" || got.LastError == "" || work.count() != 0 || overflow.count() != 0 {
				t.Fatalf("provider=%s error=%q work=%d overflow=%d, want the error to stay on claude", got.Provider, got.LastError, work.count(), overflow.count())
			}
		})
	}
}

func TestAThrottledTurnIsTriedAgainOnItsOwnAccount(t *testing.T) {
	throttled := "API Error: Server is temporarily limiting requests (not your usage limit) · This request would exceed your account's rate limit. Please try again later."
	own := &poolTestProvider{id: "claude", fail: errors.New(throttled)}
	work := &poolTestProvider{id: "claude-work", extends: "claude", accountDir: "~/.claude-work"}
	mgr := newPoolTestManager(t, true, own, work, &poolTestProvider{id: protocol.EveryAPIClaudeProviderID, extends: "claude"})
	s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, mgr, s.ID, "task")
	got, _ := mgr.Get(s.ID)
	if own.count() != 4 || got.Provider != "claude" || got.LastError == "" {
		t.Fatalf("tries=%d provider=%s error=%q, want 4 tries on claude and then its error", own.count(), got.Provider, got.LastError)
	}
	for _, account := range mgr.PoolStatus("claude").Pools[0].Accounts {
		if account.Exhausted {
			t.Errorf("%s counts as used up", account.Provider)
		}
	}
	own.setFail(nil)
	sendAndWait(t, mgr, s.ID, "again")
	if got, _ := mgr.Get(s.ID); got.Provider != "claude" || got.LastError != "" {
		t.Fatalf("provider=%s error=%q, want the next turn to succeed on claude", got.Provider, got.LastError)
	}
}
