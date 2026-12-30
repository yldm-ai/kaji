//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// interruptedProvider lets the user act at a moment that is hard to hit: while its turn runs, or while its program is asked whether anybody is signed in.
type interruptedProvider struct {
	*backupProvider
	running, asked func()
}

func (p *interruptedProvider) SignedOut(context.Context) bool {
	if p.asked != nil {
		p.asked()
	}
	return false
}

func (p *interruptedProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if p.running != nil {
		p.running()
	}
	return p.backupProvider.RunTurn(ctx, req, sink)
}

func startInterrupted(t *testing.T, own error) (mgr *Manager, id string, codex, claude *interruptedProvider) {
	t.Helper()
	codex = &interruptedProvider{backupProvider: &backupProvider{id: "codex", modes: []string{"default"}, fail: map[string]error{"big": own}}}
	claude = &interruptedProvider{backupProvider: &backupProvider{id: "claude", modes: []string{"default"}}}
	mgr = newFallbackManager(t, true, codex, claude, &backupProvider{id: "other", modes: []string{"default"}})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "codex", Model: "big", Mode: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	return mgr, ag.ID, codex, claude
}

func TestAStopEndsTheSearchForABackup(t *testing.T) {
	for name, own := range map[string]error{
		"after the tries": errRateLimit429,
		"at a limit":      &providers.UsageLimitError{Message: "You've hit your limit", ResetAt: time.Now().Add(time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			mgr, id, _, claude := startInterrupted(t, own)
			claude.asked = func() {
				if err := mgr.Stop(id); err != nil {
					t.Error(err)
				}
			}
			sendAndWait(t, mgr, id, "fix it")
			snap, _ := mgr.Get(id)
			if n := len(claude.requests()); n != 0 || snap.Provider != "codex" || snap.Model != "big" || len(snap.QueuedMessages) != 0 {
				t.Fatalf("session runs on %s %s, the backup ran %d times, queue %+v", snap.Provider, snap.Model, n, snap.QueuedMessages)
			}
			if snap.UsageLimit.WaitingForReset() {
				t.Fatalf("the stopped session goes on at the reset: %+v", snap.UsageLimit)
			}
		})
	}
}

func TestAChosenModelIsNotReplacedByABackup(t *testing.T) {
	for _, c := range []struct {
		name            string
		choose          []protocol.UpdateSessionRequest
		provider, model string
		takesOver       bool
	}{
		{"another model", []protocol.UpdateSessionRequest{{Model: "small"}}, "codex", "small", false},
		{"another provider", []protocol.UpdateSessionRequest{{Provider: "other"}}, "other", "", false},
		{"back to the first one", []protocol.UpdateSessionRequest{{Model: "small"}, {Model: "big"}}, "claude", "", true},
	} {
		for _, when := range []string{"while the turn runs", "while a backup is asked"} {
			t.Run(c.name+" "+when, func(t *testing.T) {
				mgr, id, codex, claude := startInterrupted(t, errUsedUp)
				choose := func() {
					for _, req := range c.choose {
						req.SessionID = id
						if _, err := mgr.Update(req); err != nil {
							t.Error(err)
						}
					}
				}
				if when == "while the turn runs" {
					codex.running = choose
				} else {
					claude.asked = choose
				}
				sendAndWait(t, mgr, id, "fix it")
				snap, _ := mgr.Get(id)
				if snap.Provider != c.provider || snap.Model != c.model || (len(claude.requests()) != 0) != c.takesOver {
					t.Fatalf("session is on %s %q, the backup ran %d times", snap.Provider, snap.Model, len(claude.requests()))
				}
			})
		}
	}
}
