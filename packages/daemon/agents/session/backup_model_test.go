//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// backupProvider fails with the error of the model it is asked for and answers otherwise.
type backupProvider struct {
	turnLimitProvider
	id    string
	modes []string
	// defaultMode is the mode new sessions start in, none when empty.
	defaultMode string
	fail        map[string]error
	say         map[string]string
	// signedOut is what the provider's program says about its account.
	signedOut bool
	calls     int

	mu   sync.Mutex
	reqs []providers.TurnRequest
}

func (p *backupProvider) ID() string { return p.id }

func (p *backupProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	entry := protocol.ProviderSnapshotEntry{Provider: p.id, Status: protocol.ProviderStatusReady, Enabled: true, ModelsComplete: true, DefaultModeID: p.defaultMode, Models: []protocol.AgentModelDefinition{
		{Provider: p.id, ID: "big", IsDefault: true, ThinkingOptions: []protocol.AgentSelectOption{{ID: "high"}}},
		{Provider: p.id, ID: "small"},
	}}
	for _, m := range p.modes {
		entry.Modes = append(entry.Modes, protocol.SessionMode{ID: m})
	}
	return entry
}

func (p *backupProvider) SignedOut(context.Context) bool { return p.signedOut }

func (p *backupProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	for i := range p.calls {
		id := fmt.Sprintf("%s-%s-%d", p.id, req.Model, i)
		sink.OnToolCallStart(id, "Read", &protocol.ToolCallDetail{Command: id})
		sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Command: id, Output: "ok"})
	}
	if say := p.say[req.Model]; say != "" {
		sink.OnAssistantDelta(say)
	} else if p.fail[req.Model] == nil {
		sink.OnAssistantDelta("Done by " + p.id + " " + req.Model)
	}
	return providers.TurnResult{Persistence: &protocol.SessionPersistenceHandle{Provider: p.id, ProviderSessionID: p.id + "-native"}}, p.fail[req.Model]
}

func (p *backupProvider) requests() []providers.TurnRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.reqs)
}

func newBackupManager(t *testing.T, list []protocol.BackupModel, provs ...providers.Provider) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, provs...)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{TurnRetries: 5, BackupModels: list}
	})
	return mgr
}

func createBackupSession(t *testing.T, mgr *Manager, mode string) protocol.SessionSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "own", Model: "big", ThinkingOption: "high", Mode: mode, Title: "Backup"}})
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, mgr, ag.ID, "fix it")
	return ag
}

func handovers(t *testing.T, mgr *Manager, id string) (out []string) {
	t.Helper()
	for _, r := range activeRows(t, mgr, id) {
		if h := r.Item.Handover; h != nil {
			out = append(out, r.Item.FromProvider+" "+h.FromModel+" > "+r.Item.ToProvider+" "+h.ToModel+": "+h.Error)
		}
	}
	return out
}

var (
	errRefused = errors.New("API Error: 401 invalid x-api-key")
	errUsedUp  = &providers.UsageLimitError{Message: "You've hit your limit"}
)

func TestBackupModelGoesOn(t *testing.T) {
	list := []protocol.BackupModel{{Provider: "own", Model: "big"}, {Provider: "own", Model: "small"}, {Provider: "gone", Model: "x"}, {Provider: "other", Model: "big"}}
	own := &backupProvider{id: "own", fail: map[string]error{"big": errRefused, "small": errUsedUp}}
	other := &backupProvider{id: "other", modes: []string{"default"}}
	mgr := newBackupManager(t, list, own, other)
	ag := createBackupSession(t, mgr, "")

	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || snap.AttentionReason == protocol.AttentionError || len(snap.QueuedMessages) != 0 {
		t.Fatalf("session = %s, error %q, attention %q, queue %+v", snap.Status, snap.LastError, snap.AttentionReason, snap.QueuedMessages)
	}
	if snap.Provider != "other" || snap.Model != "big" || snap.Persistence == nil || snap.Persistence.Provider != "other" {
		t.Fatalf("session runs on %s %s in %+v", snap.Provider, snap.Model, snap.Persistence)
	}
	if got := handovers(t, mgr, ag.ID); !slices.Equal(got, []string{"own big > own small: " + errRefused.Error(), "own small > other big: " + errUsedUp.Error()}) {
		t.Fatalf("handovers = %q", got)
	}
	users := 0
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineUserMessage {
			users++
		}
		if r.Item.Type == protocol.TimelineError || r.Item.Type == protocol.TimelineProviderSwitch {
			t.Errorf("unexpected row %s %q", r.Item.Type, r.Item.Text)
		}
	}
	if users != 1 {
		t.Errorf("the prompt shows %d times", users)
	}
	tries := own.requests()
	if len(tries) != 2 || tries[1].Model != "small" || tries[1].Prompt != "fix it" || tries[1].Resume == nil {
		t.Errorf("own tries = %+v", tries)
	}
	if last := other.requests(); len(last) != 1 || last[0].Resume != nil || !strings.HasSuffix(last[0].Prompt, "fix it") || !strings.Contains(last[0].Prompt, "[User] fix it") {
		t.Errorf("backup request = %+v", last)
	}

	// The next message stays with the model that works.
	sendAndWait(t, mgr, ag.ID, "thanks")
	if last := other.requests(); len(last) != 2 || last[1].Prompt != "thanks" {
		t.Errorf("next request = %+v", last)
	}
}

// A model that fails late in a long turn is replaced like one that fails at once.
func TestBackupModelGoesOnWithALongTurn(t *testing.T) {
	own := &backupProvider{id: "own", calls: 600, fail: map[string]error{"big": errUsedUp}}
	other := &backupProvider{id: "other", modes: []string{"default"}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "other", Model: "big"}}, own, other)
	ag := createBackupSession(t, mgr, "")
	if got := handovers(t, mgr, ag.ID); !slices.Equal(got, []string{"own big > other big: " + errUsedUp.Error()}) {
		snap, _ := mgr.Get(ag.ID)
		t.Fatalf("handovers = %q, session = %s, error %q", got, snap.Status, snap.LastError)
	}
}

func TestBackupModelContinuesStartedWork(t *testing.T) {
	own := &backupProvider{id: "own", say: map[string]string{"big": "Half of it"}, fail: map[string]error{"big": errOverloaded}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, own)
	ag := createBackupSession(t, mgr, "")
	reqs := own.requests()
	// The first try, three more and the backup.
	if len(reqs) != 2+backupAfterRetries {
		t.Fatalf("requests = %+v", reqs)
	}
	last := reqs[len(reqs)-1]
	if last.Model != "small" || last.Prompt != backupPrompt || last.Resume == nil || last.ThinkingOption != "" {
		t.Fatalf("backup request = %+v", last)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.LastAssistantText != "Done by own small" {
		t.Fatalf("session = %s %q", snap.Status, snap.LastAssistantText)
	}
}

func TestNoBackupModelGoesOn(t *testing.T) {
	small := []protocol.BackupModel{{Provider: "own", Model: "small"}}
	for _, c := range []struct {
		name string
		list []protocol.BackupModel
		err  error
		mode string
	}{
		{"none is set", nil, errRefused, ""},
		{"another model would fail the same way", small, errors.New("exit status 1: segmentation fault"), ""},
		{"the backup does not exist any more", []protocol.BackupModel{{Provider: "own", Model: "retired"}}, errRefused, ""},
		{"the backup does not know the permission mode", []protocol.BackupModel{{Provider: "other", Model: "big"}}, errRefused, "plan"},
	} {
		t.Run(c.name, func(t *testing.T) {
			own := &backupProvider{id: "own", modes: []string{"default", "plan"}, fail: map[string]error{"big": c.err}}
			other := &backupProvider{id: "other", modes: []string{"default", "full-access"}}
			mgr := newBackupManager(t, c.list, own, other)
			ag := createBackupSession(t, mgr, c.mode)
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusError || snap.LastError != c.err.Error() || snap.Provider != "own" || snap.Model != "big" || len(other.requests()) != 0 || len(own.requests()) != 1 {
				t.Fatalf("session = %s %q on %s %s", snap.Status, snap.LastError, snap.Provider, snap.Model)
			}
		})
	}
}

// A session that asks before it acts must not go on with a provider that never asks.
func TestBackupModelKeepsThePermissionMode(t *testing.T) {
	bot := protocol.NSGoBotProviderID
	for _, c := range []struct {
		name, own, other, mode string
		modes                  []string
		goesOn                 bool
	}{
		{"asking, only full access", "own", "other", "default", []string{"full-access"}, false},
		{"no mode set, only full access", "own", "other", "", []string{"full-access"}, false},
		{"no mode set, only an agent's own full access", "own", "other", "", []string{"bypassPermissions", "yolo", "allowAll"}, false},
		{"no mode set, no modes known", "own", "other", "", nil, false},
		{"asking, OpenCode's names", "own", "other", "default", []string{"build", "plan"}, true},
		{"asking, Muse's names", "own", "other", "", []string{"onRequest", "denyUnmatched", "allowAll"}, true},
		{"full access on both", "own", "other", "full-access", []string{"default", "full-access"}, true},
		{"full access to a bot on another computer", "own", bot, "full-access", []string{"full-access"}, false},
		{"full access from a bot on another computer", bot, "other", "full-access", []string{"default", "full-access"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			own := &backupProvider{id: c.own, modes: []string{"default", "full-access"}, fail: map[string]error{"big": errRefused}}
			other := &backupProvider{id: c.other, modes: c.modes}
			mgr := newBackupManager(t, []protocol.BackupModel{{Provider: c.other, Model: "big"}}, own, other)
			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: c.own, Model: "big", Mode: c.mode, Title: "Backup"}})
			if err != nil {
				t.Fatal(err)
			}
			sendAndWait(t, mgr, ag.ID, "fix it")
			if got := len(other.requests()) == 1; got != c.goesOn {
				t.Fatalf("the backup ran the turn: %v, want %v", got, c.goesOn)
			}
		})
	}
}

// When no backup can go on either, a session whose own model has a reset to wait for returns to it and waits.
func TestSessionReturnsToItsOwnModelToWait(t *testing.T) {
	reset := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	own := &backupProvider{id: "own", fail: map[string]error{"big": &providers.UsageLimitError{Message: "You've hit your limit", ResetAt: reset}}}
	other := &backupProvider{id: "other", modes: []string{"default"}, fail: map[string]error{"big": errRefused}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "other", Model: "big"}}, own, other)
	ag := createBackupSession(t, mgr, "")
	snap, _ := mgr.Get(ag.ID)
	if snap.Provider != "own" || snap.Model != "big" || snap.ThinkingOption != "high" || snap.Persistence == nil || snap.Persistence.Provider != "own" {
		t.Fatalf("session is on %s %s %s in %+v", snap.Provider, snap.Model, snap.ThinkingOption, snap.Persistence)
	}
	if snap.Status != protocol.SessionStatusError || !snap.UsageLimit.WaitingForReset() || !snap.UsageLimit.ResetAt.Equal(reset) || len(other.requests()) != 1 {
		t.Fatalf("session = %s, limit %+v", snap.Status, snap.UsageLimit)
	}
	// It goes on with the prompt no model answered.
	own.fail = nil
	if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, ResumeNow: true}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if reqs := own.requests(); len(reqs) != 2 || !strings.HasSuffix(reqs[1].Prompt, "fix it") {
		t.Fatalf("own requests = %+v", reqs)
	}
}

// A goal's turn that a backup model finishes stays the goal's turn.
func TestBackupModelFinishesAGoalTurn(t *testing.T) {
	own := &backupProvider{id: "own", fail: map[string]error{"big": errRefused}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, own)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "own", Model: "big", Title: "Goal"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "make it green", MaxTurns: 2}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		snap, _ := mgr.Get(ag.ID)
		if snap.Goal != nil && snap.Goal.Status != protocol.GoalActive && snap.Status == protocol.SessionStatusIdle {
			if snap.Goal.Turns != 2 || snap.Goal.Status != protocol.GoalBudgetLimited {
				t.Fatalf("goal = %+v", snap.Goal)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goal did not end: %+v, session %s %q", snap.Goal, snap.Status, snap.LastError)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if reqs := own.requests(); len(reqs) != 3 || !strings.Contains(reqs[1].Prompt, "make it green") {
		t.Fatalf("requests = %d", len(reqs))
	}
	if got := handovers(t, mgr, ag.ID); len(got) != 1 {
		t.Fatalf("handovers = %q", got)
	}
}

// A turn the agent starts by itself has no prompt; when it fails, the prompt an earlier handover kept must not go out again.
func TestBackupModelForgetsTheWorkThatWentOn(t *testing.T) {
	own := &backupProvider{id: "own", fail: map[string]error{"big": errRefused}}
	other := &backupProvider{id: "other", modes: []string{"default"}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}, {Provider: "other", Model: "big"}}, own, other)
	ag := createBackupSession(t, mgr, "")
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.Model != "small" {
		t.Fatalf("session = %s on %s", snap.Status, snap.Model)
	}
	_, _, done, ok := mgr.startAutonomousTurn(ag.ID, "turn-own")
	if !ok {
		t.Fatal("an idle session must accept an autonomous turn")
	}
	done(providers.TurnResult{}, errRefused)
	waitTurnFinished(t, mgr, ag.ID)
	if reqs := other.requests(); len(reqs) != 0 {
		t.Fatalf("the finished work was sent again: %q", reqs[0].Prompt)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusError || snap.Model != "small" {
		t.Fatalf("session = %s on %s", snap.Status, snap.Model)
	}
}

// fullBackupProvider fails with a full context window and cannot compact.
type fullBackupProvider struct{ *backupProvider }

func (p fullBackupProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsCompaction: true}
}

func (p fullBackupProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.backupProvider.RunTurn(ctx, req, sink)
	res.Usage = &protocol.SessionUsage{ContextWindowMaxTokens: 100, ContextWindowUsed: 10}
	if err != nil {
		res.Usage.ContextWindowUsed = 95
	}
	return res, err
}

func (p fullBackupProvider) Compact(context.Context, providers.CompactRequest, providers.EventSink) (providers.TurnResult, error) {
	return providers.TurnResult{}, errRefused
}

// A turn another model goes on with is not over, so nothing is compacted in between.
func TestBackupModelGoesOnBeforeACompaction(t *testing.T) {
	own := fullBackupProvider{&backupProvider{id: "own", fail: map[string]error{"big": errRefused}}}
	mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, own)
	mgr.SetAutoCompactDefault(func() protocol.AutoCompactConfig {
		return protocol.AutoCompactConfig{Enabled: true, ThresholdPercent: 85}
	})
	ag := createBackupSession(t, mgr, "")
	snap, _ := mgr.Get(ag.ID)
	if reqs := own.requests(); len(reqs) != 2 || reqs[1].Model != "small" || snap.Status != protocol.SessionStatusIdle || len(snap.QueuedMessages) != 0 {
		t.Fatalf("session = %s %q, queue %q, %d requests", snap.Status, snap.LastError, queuedTexts(snap), len(reqs))
	}
}

type statusBackupProvider struct {
	*backupProvider
	status  protocol.ProviderStatus
	extends string
}

func (p *statusBackupProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	e := p.backupProvider.Snapshot(ctx)
	if p.status != "" {
		e.Status = p.status
	}
	e.Extends = p.extends
	return e
}

func newFallbackManager(t *testing.T, autoFallback bool, provs ...providers.Provider) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, provs...)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{TurnRetries: 5, ProviderFallback: autoFallback}
	})
	return mgr
}

var (
	errRateLimit429  = errors.New("exceeded retry limit, last status: 429 Too Many Requests")
	errCannotConnect = errors.New("cannot connect to model")
	errConnRefused   = errors.New("API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)")
)

func TestProviderFallbackRotationCodexClaudeAntigravity(t *testing.T) {
	codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": errRateLimit429}}
	claude := &backupProvider{id: "claude", modes: []string{"default"}, fail: map[string]error{"": errCannotConnect}}
	antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}}
	mgr := newFallbackManager(t, true, codex, claude, antigravity)

	worktree := t.TempDir()
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd: worktree,
		Config: protocol.SessionConfig{
			Provider: "codex",
			Model:    "big",
			Mode:     "default",
			Title:    "Rotation",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, mgr, ag.ID, "implement feature")

	snap, _ := mgr.Get(ag.ID)
	if snap.ID != ag.ID || snap.Cwd != worktree {
		t.Fatalf("session identity/worktree changed: id=%q cwd=%q", snap.ID, snap.Cwd)
	}
	if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || snap.Provider != "antigravity" {
		t.Fatalf("session = %s %q on %s", snap.Status, snap.LastError, snap.Provider)
	}
	// Each failing provider retried backupAfterRetries times before handing over.
	if got := len(codex.requests()); got != 1+backupAfterRetries {
		t.Fatalf("codex attempts = %d, want %d", got, 1+backupAfterRetries)
	}
	if got := len(claude.requests()); got != 1+backupAfterRetries {
		t.Fatalf("claude attempts = %d, want %d", got, 1+backupAfterRetries)
	}
	agReqs := antigravity.requests()
	if len(agReqs) != 1 || !strings.Contains(agReqs[0].Prompt, "[User] implement feature") {
		t.Fatalf("antigravity requests = %+v", agReqs)
	}
	if got := handovers(t, mgr, ag.ID); !slices.Equal(got, []string{
		"codex big > claude : " + errRateLimit429.Error(),
		"claude  > antigravity : " + errCannotConnect.Error(),
	}) {
		t.Fatalf("handovers = %q", got)
	}
	if snap.Labels[protocol.LabelProviderFallbackFrom] != "codex" ||
		snap.Labels[protocol.LabelProviderFallbackModel] != "big" ||
		snap.Labels[protocol.LabelProviderFallbackError] != errCannotConnect.Error() {
		t.Fatalf("fallback labels = %+v", snap.Labels)
	}

	// Manually switching provider clears the fallback notice labels.
	updated, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Provider: "codex", Model: "big"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Labels[protocol.LabelProviderFallbackFrom] != "" ||
		updated.Labels[protocol.LabelProviderFallbackModel] != "" ||
		updated.Labels[protocol.LabelProviderFallbackError] != "" {
		t.Fatalf("fallback labels not cleared after manual switch: %+v", updated.Labels)
	}
}

func TestProviderFallbackCyclicWrapAndSkipUnavailable(t *testing.T) {
	t.Run("claude -> antigravity -> codex", func(t *testing.T) {
		codex := &backupProvider{id: "codex", modes: []string{"default"}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}, fail: map[string]error{"big": errRateLimit429}}
		antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}, fail: map[string]error{"": errRateLimit429}}
		mgr := newFallbackManager(t, true, codex, claude, antigravity)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "wrap around")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusIdle || snap.Provider != "codex" {
			t.Fatalf("session = %s on %s, err=%q", snap.Status, snap.Provider, snap.LastError)
		}
		if snap.Labels[protocol.LabelProviderFallbackFrom] != "claude" {
			t.Fatalf("fallback from = %q, want claude", snap.Labels[protocol.LabelProviderFallbackFrom])
		}
	})

	t.Run("antigravity skips unavailable codex and uses claude", func(t *testing.T) {
		codex := &statusBackupProvider{backupProvider: &backupProvider{id: "codex", modes: []string{"default"}}, status: protocol.ProviderStatusUnavailable}
		claude := &backupProvider{id: "claude", modes: []string{"default"}}
		antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}, fail: map[string]error{"big": errRateLimit429}}
		mgr := newFallbackManager(t, true, codex, claude, antigravity)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "antigravity", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "skip unavailable")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusIdle || snap.Provider != "claude" || len(codex.requests()) != 0 {
			t.Fatalf("session = %s on %s, codex calls=%d", snap.Status, snap.Provider, len(codex.requests()))
		}
	})
}

func TestProviderFallbackAllFailNoLoop(t *testing.T) {
	t.Run("stops cleanly without looping back to codex", func(t *testing.T) {
		codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": errRateLimit429, "": errRateLimit429}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}, fail: map[string]error{"": errRateLimit429}}
		antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}, fail: map[string]error{"": errCannotConnect}}
		mgr := newFallbackManager(t, true, codex, claude, antigravity)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "all fail")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || snap.Model != "big" || snap.LastError != errRateLimit429.Error() {
			t.Fatalf("session = %s %q on %s %s", snap.Status, snap.LastError, snap.Provider, snap.Model)
		}
		// codex must not be tried a second time after antigravity fails.
		if got := len(codex.requests()); got != 1+backupAfterRetries {
			t.Fatalf("codex attempts = %d, want %d (must not loop)", got, 1+backupAfterRetries)
		}
	})

	t.Run("returns to original provider with usage reset and clears fallback labels", func(t *testing.T) {
		reset := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
		codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": &providers.UsageLimitError{Message: "Rate limit reached", ResetAt: reset}}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}, fail: map[string]error{"": errRateLimit429}}
		antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}, fail: map[string]error{"": errCannotConnect}}
		mgr := newFallbackManager(t, true, codex, claude, antigravity)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "wait for reset")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || !snap.UsageLimit.WaitingForReset() {
			t.Fatalf("session = %s on %s limit=%+v", snap.Status, snap.Provider, snap.UsageLimit)
		}
		if snap.Labels[protocol.LabelProviderFallbackFrom] != "" {
			t.Fatalf("fallback labels should be cleared when returning to original provider: %+v", snap.Labels)
		}
	})
}

// A provider that took over and is not signed in must not keep the session: the next one goes on, or the session is back on its own.
func TestProviderFallbackPassesOverASignedOutProvider(t *testing.T) {
	errSignedOut := errors.New("API Error: 401 Unauthorized: not logged in, run /login")
	start := func(t *testing.T, own error, provs ...providers.Provider) (*Manager, protocol.SessionSnapshot) {
		t.Helper()
		codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": own}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}, fail: map[string]error{"": errSignedOut}}
		mgr := newFallbackManager(t, true, append(provs, claude, codex)...)
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", ThinkingOption: "high", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "fix it")
		if got := len(claude.requests()); own != errSignedOut && got != 1 {
			t.Fatalf("the signed-out provider was asked %d times", got)
		}
		snap, _ := mgr.Get(ag.ID)
		return mgr, snap
	}

	t.Run("the next provider goes on", func(t *testing.T) {
		antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}}
		mgr, snap := start(t, errRateLimit429, antigravity)
		if snap.Status != protocol.SessionStatusIdle || snap.Provider != "antigravity" || snap.Labels[protocol.LabelProviderFallbackFrom] != "codex" || len(handovers(t, mgr, snap.ID)) != 2 {
			t.Fatalf("session = %s on %s, labels %v, handovers %q", snap.Status, snap.Provider, snap.Labels, handovers(t, mgr, snap.ID))
		}
		if reqs := antigravity.requests(); len(reqs) != 1 || !strings.HasSuffix(reqs[0].Prompt, "fix it") {
			t.Fatalf("requests = %+v", reqs)
		}
	})

	t.Run("nobody is left", func(t *testing.T) {
		for _, own := range []error{errRateLimit429, errConnRefused} {
			mgr, snap := start(t, own)
			if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || snap.Model != "big" || snap.ThinkingOption != "high" || snap.LastError != own.Error() {
				t.Fatalf("session = %s %q on %s %s %s", snap.Status, snap.LastError, snap.Provider, snap.Model, snap.ThinkingOption)
			}
			if snap.Labels[protocol.LabelProviderFallbackFrom] != "" || (snap.UsageLimit != nil) != (own == errRateLimit429) || len(snap.QueuedMessages) != 0 {
				t.Fatalf("labels %v, limit %+v, queue %+v", snap.Labels, snap.UsageLimit, snap.QueuedMessages)
			}
			// The failure that is shown is the one of the session's own provider.
			if last := lastRowOf(t, mgr, snap.ID); last.Type != protocol.TimelineError || last.Text != own.Error() || last.ErrorCode == protocol.ErrorCodeTurnSignIn {
				t.Fatalf("last row = %+v", last)
			}
		}
	})

	t.Run("its own refusal stays", func(t *testing.T) {
		antigravity := &backupProvider{id: "antigravity", modes: []string{"default"}}
		_, snap := start(t, errSignedOut, antigravity)
		if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || len(antigravity.requests()) != 0 {
			t.Fatalf("session = %s on %s", snap.Status, snap.Provider)
		}
	})
}

func TestProviderFallbackTakesOnlyAReadyProvider(t *testing.T) {
	errNoCredit := errors.New("Credit balance is too low")
	for _, c := range []struct {
		name string
		// Antigravity and then Codex are asked after Claude Code.
		antigravity, codex *backupProvider
		provider           string
		asked              [2]int
	}{
		{"nobody is signed in to the others", &backupProvider{signedOut: true}, &backupProvider{signedOut: true}, "claude", [2]int{0, 0}},
		{"the first one is signed out", &backupProvider{signedOut: true}, &backupProvider{}, "codex", [2]int{0, 1}},
		{"the first one cannot tell and refuses", &backupProvider{fail: map[string]error{"": errRefused}}, &backupProvider{signedOut: true}, "claude", [2]int{1, 0}},
		{"the first one ends at once", &backupProvider{fail: map[string]error{"": errors.New("exit status 1")}}, &backupProvider{signedOut: true}, "claude", [2]int{1, 0}},
		{"both end at once", &backupProvider{fail: map[string]error{"": errors.New("exit status 1")}}, &backupProvider{fail: map[string]error{"": errConnRefused}}, "claude", [2]int{1, 1}},
		{"the first one stops in the middle", &backupProvider{say: map[string]string{"": "I looked at it."}, fail: map[string]error{"": errors.New("exit status 1")}}, &backupProvider{signedOut: true}, "antigravity", [2]int{1, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			claude := &backupProvider{id: "claude", modes: []string{"default"}, fail: map[string]error{"big": errNoCredit}}
			antigravity, codex := c.antigravity, c.codex
			antigravity.id, antigravity.modes = "antigravity", []string{"default"}
			codex.id, codex.modes = "codex", []string{"default"}
			mgr := newFallbackManager(t, true, claude, codex, antigravity)
			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "claude", Model: "big", ThinkingOption: "high", Mode: "default"}})
			if err != nil {
				t.Fatal(err)
			}
			sendAndWait(t, mgr, ag.ID, "check the invoice")
			snap, _ := mgr.Get(ag.ID)
			if snap.Provider != c.provider || len(antigravity.requests()) != c.asked[0] || len(codex.requests()) != c.asked[1] {
				t.Fatalf("session = %s on %s, asked %d and %d", snap.Status, snap.Provider, len(antigravity.requests()), len(codex.requests()))
			}
			if c.provider != "claude" {
				return
			}
			if snap.Status != protocol.SessionStatusError || snap.LastError != errNoCredit.Error() || snap.Model != "big" || snap.ThinkingOption != "high" || snap.Labels[protocol.LabelProviderFallbackFrom] != "" {
				t.Fatalf("session = %s %q on %s %s, labels %v", snap.Status, snap.LastError, snap.Model, snap.ThinkingOption, snap.Labels)
			}
			if last := lastRowOf(t, mgr, ag.ID); last.ErrorCode != protocol.ErrorCodeTurnNoCredit || last.FromProvider != "claude" || last.Text != errNoCredit.Error() || last.TurnID == "" {
				t.Fatalf("last row = %+v", last)
			}
		})
	}
}

func TestProviderFallbackEveryAPIRotation(t *testing.T) {
	bareClaude := &backupProvider{id: "claude", modes: []string{"default"}}
	eaCodex := &backupProvider{id: protocol.EveryAPICodexProviderID, modes: []string{"default"}, fail: map[string]error{"big": errRateLimit429}}
	eaClaude := &backupProvider{id: protocol.EveryAPIClaudeProviderID, modes: []string{"default"}}
	mgr := newFallbackManager(t, true, bareClaude, eaCodex, eaClaude)

	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: protocol.EveryAPICodexProviderID, Model: "big", Mode: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, mgr, ag.ID, "everyapi rotate")
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || snap.Provider != protocol.EveryAPIClaudeProviderID || len(bareClaude.requests()) != 0 {
		t.Fatalf("session = %s on %s, bareClaude=%d", snap.Status, snap.Provider, len(bareClaude.requests()))
	}
}

func TestProviderFallbackDisabledAndErrorBoundaries(t *testing.T) {
	t.Run("disabled config does not auto-rotate", func(t *testing.T) {
		codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": errRateLimit429}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}}
		mgr := newFallbackManager(t, false, codex, claude)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "stay put")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || len(claude.requests()) != 0 {
			t.Fatalf("session = %s on %s, claude=%d", snap.Status, snap.Provider, len(claude.requests()))
		}
	})

	t.Run("401 refused login does not auto-rotate", func(t *testing.T) {
		codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": errRefused}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}}
		mgr := newFallbackManager(t, true, codex, claude)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "needs sign in")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || len(claude.requests()) != 0 {
			t.Fatalf("session = %s on %s, claude=%d", snap.Status, snap.Provider, len(claude.requests()))
		}
	})

	t.Run("connection refused rotates immediately without retrying same provider", func(t *testing.T) {
		codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": errConnRefused}}
		claude := &backupProvider{id: "claude", modes: []string{"default"}}
		mgr := newFallbackManager(t, true, codex, claude)

		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"}})
		if err != nil {
			t.Fatal(err)
		}
		sendAndWait(t, mgr, ag.ID, "endpoint refused")
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusIdle || snap.Provider != "claude" {
			t.Fatalf("session = %s on %s", snap.Status, snap.Provider)
		}
		if got := len(codex.requests()); got != 1 {
			t.Fatalf("codex attempts = %d, want 1", got)
		}
	})
}

func TestProviderFallbackKeepsACPModeAliases(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
	}{
		{"plan maps to read-only", protocol.SessionModePlan},
		{"full-access maps to yolo", protocol.SessionModeFullAccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codex := &backupProvider{id: "codex", modes: []string{"default", "plan", "full-access"}, fail: map[string]error{"big": errCannotConnect}}
			claude := &statusBackupProvider{backupProvider: &backupProvider{id: "claude", modes: []string{"default"}}, status: protocol.ProviderStatusUnavailable}
			antigravity := &backupProvider{id: "antigravity", modes: []string{"code", "read-only", "yolo"}}
			mgr := newFallbackManager(t, true, codex, claude, antigravity)

			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: tc.mode}})
			if err != nil {
				t.Fatal(err)
			}
			sendAndWait(t, mgr, ag.ID, "keep mode")
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusIdle || snap.Provider != "antigravity" || snap.Mode != tc.mode {
				t.Fatalf("session = %s on %s mode=%q", snap.Status, snap.Provider, snap.Mode)
			}
		})
	}
}

func TestAuthFailureOnBackupModelDoesNotTriggerAutoRotate(t *testing.T) {
	codex := &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": errRefused, "small": errRefused}}
	claude := &backupProvider{id: "claude", modes: []string{"default"}}
	mgr, _ := newRewindTestManager(t, codex, claude)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{
			TurnRetries:      1,
			ProviderFallback: true,
			BackupModels:     []protocol.BackupModel{{Provider: "codex", Model: "small"}},
		}
	})
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, mgr, ag.ID, "auth failed")
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusError || snap.Provider != "codex" || len(claude.requests()) != 0 {
		t.Fatalf("auth error on backup model escalated to provider rotation: status=%s provider=%s claudeReqs=%d", snap.Status, snap.Provider, len(claude.requests()))
	}
}
