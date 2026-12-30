//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldTurnProvider is a limitProvider whose turns, once they run, go on until the test ends.
type heldTurnProvider struct {
	*limitProvider
	release chan struct{}
}

func newLongTurnProvider(t *testing.T, failures int) heldTurnProvider {
	p := heldTurnProvider{&limitProvider{Provider: providers.NewMockProvider(), failures: failures, resetAt: time.Now().Add(time.Hour)}, make(chan struct{})}
	t.Cleanup(func() { close(p.release) })
	return p
}

func (p heldTurnProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.limitProvider.RunTurn(ctx, req, sink)
	if err == nil {
		<-p.release
	}
	return res, err
}

// watchedMinutes waits until the running turn of the session is watched and returns its stall limit.
func watchedMinutes(t *testing.T, mgr *Manager, sessionID string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		mgr.stall.mu.Lock()
		w := mgr.stall.turns[sessionID]
		mgr.stall.mu.Unlock()
		if w != nil {
			return w.minutes
		}
	}
	t.Fatal("no turn is watched")
	return 0
}

// A scheduled run may be allowed to stay silent for hours. That still holds when the daemon goes on with the turn itself.
func TestTurnKeepsItsStallLimitWhenTheDaemonGoesOnWithIt(t *testing.T) {
	const minutes = 300
	t.Run("after a usage limit", func(t *testing.T) {
		p := newLongTurnProvider(t, 1)
		mgr, _ := newRewindTestManager(t, p)
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}})
		if err != nil {
			t.Fatal(err)
		}
		send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Train the model", TurnStallMinutes: new(minutes)})
		snap := waitSession(t, mgr, ag.ID, limited)
		if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, RunID: snap.UsageLimit.RunID, ResumeNow: true}); err != nil {
			t.Fatal(err)
		}
		if got := watchedMinutes(t, mgr, ag.ID); got != minutes {
			t.Errorf("the turn may stay silent for %d minutes, want %d", got, minutes)
		}
	})
	for name, survives := range map[string]bool{"after a restart": false, "in a worker that outlived the daemon": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			st, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			first, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
			if err != nil {
				t.Fatal(err)
			}
			p := newLongTurnProvider(t, 0)
			first.getRegistry().Register(p)
			ag, err := first.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}})
			if err != nil {
				t.Fatal(err)
			}
			send(t, first, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Train the model", TurnStallMinutes: new(minutes)})
			watchedMinutes(t, first, ag.ID)
			first.CaptureRunningForRestart()
			running, _ := first.Get(ag.ID)
			_ = st.Close()

			st, err = store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			reg := providers.NewRegistry(protocol.DaemonConfig{})
			if survives {
				host := survivingTurn{turnID: running.ActiveTurnID, end: make(chan struct{})}
				t.Cleanup(func() { close(host.end) })
				reg = providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host)
			}
			reg.Register(newLongTurnProvider(t, 0))
			second, err := NewManager(st, reg)
			if err != nil {
				t.Fatal(err)
			}
			second.ReattachSessions()
			second.ResumeRecoveredSessions("")
			if got := watchedMinutes(t, second, ag.ID); got != minutes {
				t.Errorf("the turn may stay silent for %d minutes, want %d", got, minutes)
			}
		})
	}
}
