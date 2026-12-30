//go:build !js

package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cutProvider runs a turn that only the daemon ends, and then the one that goes on with it.
type cutProvider struct {
	*providers.MockProvider
	started chan struct{}
	// deaf is closed when a turn that does not hear of its end may return.
	deaf chan struct{}

	mu    sync.Mutex
	turns []providers.TurnRequest
}

func newCutProvider() *cutProvider {
	return &cutProvider{MockProvider: providers.NewMockProvider(), started: make(chan struct{})}
}

func (p *cutProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.turns = append(p.turns, req)
	first := len(p.turns) == 1
	p.mu.Unlock()
	if !first {
		sink.OnAssistantDelta("the rest")
		return providers.TurnResult{Usage: &protocol.SessionUsage{InputTokens: 10, OutputTokens: 1}}, nil
	}
	sink.OnAssistantDelta("half of it")
	sink.OnUsage(protocol.SessionUsage{InputTokens: 1000, OutputTokens: 200})
	close(p.started)
	if p.deaf != nil {
		<-p.deaf
		return providers.TurnResult{}, nil
	}
	<-ctx.Done()
	// An agent takes a moment to end.
	time.Sleep(700 * time.Millisecond)
	return providers.TurnResult{Persistence: &protocol.SessionPersistenceHandle{Provider: "demo", ProviderSessionID: "kept"}}, ctx.Err()
}

func (p *cutProvider) turn(i int) (providers.TurnRequest, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i >= len(p.turns) {
		return providers.TurnRequest{}, false
	}
	return p.turns[i], true
}

func usedTokens(t *testing.T, d *Daemon) (turns int, input, output int64) {
	t.Helper()
	h, err := d.store.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range h.Rows {
		turns, input, output = turns+r.Turns, input+r.InputTokens, output+r.OutputTokens
	}
	return turns, input, output
}

// A daemon replaces itself with every release. What a turn it ends used, and where its agent was, is known to the next one, which goes on with the turn and counts nothing twice.
func TestTurnThatTheCloseEndsKeepsItsUsage(t *testing.T) {
	home, p := t.TempDir(), newCutProvider()
	start := func() *Daemon {
		d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	d := start()
	s, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "work"})
	if err != nil {
		t.Fatal(err)
	}
	<-p.started
	d.Close()

	next := start()
	res, err := next.sessions.WaitForWork(t.Context(), s.ID)
	if err != nil || res.LastMessage != "the rest" {
		t.Fatalf("after the restart = %+v, %v", res, err)
	}
	if again, ok := p.turn(1); !ok || again.Resume == nil || again.Resume.ProviderSessionID != "kept" {
		t.Errorf("the next daemon goes on with %+v", again.Resume)
	}
	if turns, input, output := usedTokens(t, next); turns != 2 || input != 1010 || output != 201 {
		t.Errorf("the history has %d turns with %d and %d tokens, want 2 with 1010 and 201", turns, input, output)
	}
	if got, _ := next.sessions.Get(s.ID); got.Work == nil || got.Work.Turns != 2 || got.Work.Total.InputTokens != 1010 {
		t.Errorf("the session counts %+v, want 2 turns with 1010 tokens", got.Work)
	}
}

// Whoever replaces the daemon does not wait for an agent that never answers.
func TestTurnThatNeverEndsDoesNotHoldTheClose(t *testing.T) {
	p := newCutProvider()
	p.deaf = make(chan struct{})
	defer close(p.deaf)
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if _, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "work"}); err != nil {
		t.Fatal(err)
	}
	<-p.started
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		d.Close()
	}()
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("the daemon does not close")
	}
}
