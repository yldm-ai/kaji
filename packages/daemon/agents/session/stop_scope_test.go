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

// Between the end of a turn and the start of the message that waited behind it no turn runs that a stop could end.
func TestStopBetweenTwoTurnsStopsTheNextOne(t *testing.T) {
	prov := newHeldProvider("alpha")
	mgr, _ := newRewindTestManager(t, prov)
	snap := startSession(t, mgr, "alpha", "one")
	<-prov.started
	for _, text := range []string{"two", "three"} {
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	la, _ := mgr.lookup(snap.ID)
	var stop sync.Once
	mgr.Subscribe("stop", Listener{OnSessionUpdate: func(s protocol.SessionSnapshot) {
		if s.Status == protocol.SessionStatusIdle {
			stop.Do(func() {
				if err := mgr.Abort(s.ID); err != nil {
					t.Error(err)
				}
			})
		}
	}})
	close(prov.release)
	waitFor(t, "the session to rest", func() bool {
		la.mu.Lock()
		defer la.mu.Unlock()
		return la.snap.Status == protocol.SessionStatusIdle && la.handover == nil && len(la.snap.QueuedMessages) < 2
	})
	got, _ := mgr.Get(snap.ID)
	if q := queuedTexts(got); !slices.Equal(q, []string{"three"}) || slices.Contains(prov.prompts(), "three") {
		t.Fatalf("the stop was lost: ran %q, queue %q", prov.prompts(), q)
	}
}

func TestClearGoalLeavesATurnThatFollowsTheGoalTurn(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), gate: make(chan struct{}, 2)}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Make the parser tests pass"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the goal turn", func() bool { return len(p.received()) == 1 })
	la, _ := mgr.lookup(ag.ID)
	active := func() string {
		la.mu.Lock()
		defer la.mu.Unlock()
		return la.snap.ActiveTurnID
	}
	var once sync.Once
	mgr.Subscribe("clear", Listener{OnSessionUpdate: func(s protocol.SessionSnapshot) {
		if s.Goal != nil {
			return
		}
		once.Do(func() {
			// The goal turn ends by itself here, and the user goes on with a message.
			p.release()
			waitFor(t, "the goal turn to end", func() bool { return active() == "" })
			if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "mine"}); err != nil {
				t.Error(err)
			}
			waitFor(t, "the user's turn", func() bool { return slices.Contains(p.received(), "mine") })
		})
	}})
	if _, err := mgr.ClearGoal(ag.ID); err != nil {
		t.Fatal(err)
	}
	p.release()
	waitFor(t, "the user's turn to end", func() bool { return active() == "" })
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.lastTurnCanceled {
		t.Fatal("clearing the goal stopped the user's turn")
	}
}

func TestStopTurnLeavesATurnThatStartedMeanwhile(t *testing.T) {
	mgr, _ := newRewindTestManager(t, newHeldProvider("alpha"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	next, cancelNext := context.WithCancel(context.Background())
	defer cancelNext()
	la := &liveSession{snap: protocol.SessionSnapshot{ID: "se-1", Provider: "alpha", ActiveTurnID: "turn-1"}, cancelTurn: cancel}
	mgr.mu.Lock()
	mgr.sessions["se-1"] = la
	mgr.mu.Unlock()

	settled, done := make(chan struct{}), make(chan struct{})
	la.mu.Lock()
	go func() {
		defer close(done)
		mgr.stopTurn(la, "se-1", "turn-1", settled, func() {}, func(error) {}, time.Second, errors.New("stalled"))
	}()
	time.Sleep(20 * time.Millisecond)
	go func() {
		la.mu.Lock()
		defer la.mu.Unlock()
		la.snap.ActiveTurnID, la.cancelTurn = "turn-2", cancelNext
		close(settled)
	}()
	time.Sleep(20 * time.Millisecond)
	// A waiter that finds the lock taken again gets it handed over next, and after it the others in their order: turn-2 starts as soon as stopTurn lets go of the lock.
	la.mu.Unlock()
	la.mu.Lock()
	time.Sleep(5 * time.Millisecond)
	la.mu.Unlock()
	<-done
	if ctx.Err() == nil || next.Err() != nil {
		t.Fatalf("turn-1 stopped: %v, turn-2 stopped: %v", ctx.Err() != nil, next.Err() != nil)
	}
}

// turnSettings records the stall limit of every turn that starts.
func turnSettings(mgr *Manager) func() []int {
	var mu sync.Mutex
	var minutes []int
	mgr.Subscribe("settings", Listener{OnStreamEvent: func(ev protocol.SessionStreamEvent) {
		if ev.Type != protocol.StreamTurnStarted {
			return
		}
		limit := 0
		mgr.stall.mu.Lock()
		if w := mgr.stall.turns[ev.SessionID]; w != nil {
			limit = w.minutes
		}
		mgr.stall.mu.Unlock()
		mu.Lock()
		minutes = append(minutes, limit)
		mu.Unlock()
	}})
	return func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(minutes)
	}
}

// overflowOnceProvider fails its first turn on a full context window.
type overflowOnceProvider struct {
	*heldProvider
	once sync.Once
}

func (p *overflowOnceProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.recordingProvider.RunTurn(ctx, req, sink)
	p.once.Do(func() { err = &providers.ContextWindowExceededError{Message: "the context window is full"} })
	return res, err
}

func TestPromptSentAgainKeepsItsSettings(t *testing.T) {
	stall := 90
	send := func(t *testing.T, mgr *Manager, id string) {
		t.Helper()
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "fix it", Spoken: true, TurnStallMinutes: &stall}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, minutes []int, first, again string) {
		t.Helper()
		if want := spokenPrompt("fix it"); first != want || again != want {
			t.Errorf("prompts = %q and %q, want %q twice", first, again, want)
		}
		if !slices.Equal(minutes, []int{stall, stall}) {
			t.Errorf("stall limits = %v, want %d twice", minutes, stall)
		}
	}
	t.Run("after an overflow", func(t *testing.T) {
		prov := &overflowOnceProvider{heldProvider: newHeldProvider("alpha")}
		close(prov.release)
		mgr, _ := newRewindTestManager(t, prov)
		snap := startSession(t, mgr, "alpha", "")
		minutes := turnSettings(mgr)
		send(t, mgr, snap.ID)
		waitFor(t, "the prompt to run again", func() bool { return len(prov.prompts()) == 2 })
		check(t, minutes(), prov.prompts()[0], prov.prompts()[1])
	})
	t.Run("by a backup model", func(t *testing.T) {
		prov := &backupProvider{id: "own", fail: map[string]error{"big": errRefused}}
		mgr := newBackupManager(t, []protocol.BackupModel{{Provider: "own", Model: "small"}}, prov)
		snap, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "own", Model: "big", Title: "Backup"}})
		if err != nil {
			t.Fatal(err)
		}
		minutes := turnSettings(mgr)
		send(t, mgr, snap.ID)
		waitFor(t, "the prompt to run again", func() bool { return len(prov.requests()) == 2 })
		check(t, minutes(), prov.requests()[0].Prompt, prov.requests()[1].Prompt)
	})
}
