//go:build !js

package boards

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What keeps every card from starting, such as a full disk, must not use up the whole column in one night.
func TestAutoRunStopsWhenNothingStarts(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	for i := range 6 {
		if _, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: fmt.Sprintf("card %d", i), Prompt: "do it"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	ops.failStart = errors.New("no space left on device")
	for range 5 {
		d.autoRun()
	}
	_, cards, err := d.Cards(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, c := range cards {
		if c.Error != "" {
			failed++
		}
	}
	if failed != 2 {
		t.Fatalf("%d of 6 cards were given up for the same reason", failed)
	}
	if boards, err := d.ListBoards("proj-1"); err != nil || !boards[0].AutoRun.Stopped {
		t.Fatalf("the board does not say why it stopped: %+v, %v", boards, err)
	}

	// Setting auto-run again goes on.
	ops.failStart = nil
	if b, err = d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true}); err != nil || b.AutoRun.Stopped {
		t.Fatalf("auto-run set again = %+v, %v", b.AutoRun, err)
	}
	d.autoRun()
	if n := statuses(t, d, b.ID)[protocol.BoardInProgress]; n != 2 {
		t.Fatalf("%d cards in progress", n)
	}
}

// One card that fails is about that card. It gives its place to the next one.
func TestAutoRunGoesOnAfterOneFailedCard(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	for i := range 3 {
		if _, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: fmt.Sprintf("card %d", i), Prompt: "do it"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	settle := func(failed bool) {
		_, cards, err := d.Cards(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cards {
			if c.Status == protocol.BoardInProgress && c.Error == "" {
				s := ops.sessions[c.SessionID]
				s.Status, s.LastError = protocol.SessionStatusError, "it broke"
				ops.sessions[c.SessionID] = s
				time.Sleep(2 * time.Millisecond)
				d.TurnSettled(session.TurnSettled{Session: s, Failed: failed})
				return
			}
		}
		t.Fatal("no card at work")
	}
	d.autoRun()
	settle(true)
	d.autoRun()
	settle(false)
	d.autoRun()
	if got := statuses(t, d, b.ID); got[protocol.BoardInProgress] != 2 || got[protocol.BoardInReview] != 1 || len(ops.started) != 3 {
		t.Fatalf("columns %v, started %v", got, ops.started)
	}
}

// A card whose chat waits for its usage limit goes on at the reset, so it keeps its place and has not failed.
func TestACardAtItsUsageLimitHasNotFailed(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	c := startedCard(t, d, b)
	reset := time.Now().Add(time.Hour)
	s := ops.sessions[c.SessionID]
	s.Status, s.LastError, s.UsageLimit = protocol.SessionStatusError, "limit", &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &reset}
	d.TurnSettled(session.TurnSettled{Session: s, Failed: true})
	if got, err := d.Card(c.ID); err != nil || got.Error != "" || got.Status != protocol.BoardInProgress {
		t.Fatalf("card = %+v, %v", got, err)
	}
}

// A card that failed can be started over, one at work cannot, and a start that fails keeps the way to the old chat.
func TestACardStartsOver(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	c := startedCard(t, d, b)
	again := protocol.BoardCardStartRequest{CardID: c.ID}
	if _, err := d.StartCard(t.Context(), again); err == nil {
		t.Fatal("a card at work was started again")
	}
	s := ops.sessions[c.SessionID]
	s.Status, s.LastError = protocol.SessionStatusError, "it broke"
	ops.sessions[c.SessionID] = s
	d.TurnSettled(session.TurnSettled{Session: s, Failed: true})
	ops.failStart = errors.New("no room")
	if _, err := d.StartCard(t.Context(), again); err == nil {
		t.Fatal("the start did not fail")
	}
	if got, _ := d.Card(c.ID); got.Status != protocol.BoardTodo || got.SessionID != c.SessionID || got.Error != "no room" {
		t.Fatalf("after a failed start = %+v", got)
	}
	ops.failStart = nil
	got, err := d.StartCard(t.Context(), again)
	if err != nil || got.Status != protocol.BoardInProgress || got.SessionID == c.SessionID || got.WorkspaceID == c.WorkspaceID || got.Error != "" {
		t.Fatalf("started over = %+v, %v", got, err)
	}
	// The old chat speaks for the card no longer.
	d.TurnSettled(session.TurnSettled{Session: s})
	if got, _ := d.Card(c.ID); got.Status != protocol.BoardInProgress {
		t.Fatalf("the old chat moved the card to %s", got.Status)
	}
}

// Cards that failed under a daemon without BoardAutoRun.Since do not stop auto-run after the update.
func TestOldFailuresDoNotStopAutoRun(t *testing.T) {
	d, _, b := newTestDispatcher(t)
	for _, id := range []string{"card-a", "card-b"} {
		if _, err := d.store.SaveBoardCard(protocol.BoardCard{ID: id, BoardID: b.ID, Title: id, Status: protocol.BoardTodo, Error: "it broke"}); err != nil {
			t.Fatal(err)
		}
	}
	b.AutoRun = protocol.BoardAutoRun{Enabled: true, Concurrency: 1}
	if _, err := d.store.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	d.Start()
	d.Close()
	if boards, err := d.ListBoards("proj-1"); err != nil || boards[0].AutoRun.Stopped || boards[0].AutoRun.Since == nil {
		t.Fatalf("after the update = %+v, %v", boards, err)
	}
}

func startedCard(t *testing.T, d *Dispatcher, b protocol.Board) protocol.BoardCard {
	t.Helper()
	c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "card", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = d.StartCard(t.Context(), protocol.BoardCardStartRequest{CardID: c.ID}); err != nil {
		t.Fatal(err)
	}
	return c
}

// A card whose start the end of the daemon cut off has no session to wait for.
func TestACardWithoutItsSessionGoesBack(t *testing.T) {
	d, _, b := newTestDispatcher(t)
	c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "card", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	c.Status, c.SessionID, c.WorkspaceID = protocol.BoardInProgress, "se-gone", "ws-gone"
	now := d.now()
	c.StartedAt = &now
	if _, err := d.store.SaveBoardCard(c); err != nil {
		t.Fatal(err)
	}
	d.Start()
	d.Close()
	got, err := d.Card(c.ID)
	if err != nil || got.Status != protocol.BoardTodo || got.Error == "" || got.Started() {
		t.Fatalf("the card is still %s without a word, %v", got.Status, err)
	}
}

// A card whose session was made but not asked before the daemon ended has nothing to wait for either. One whose session was asked goes on.
func TestACardWhoseSessionWasNeverAskedGoesBack(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	cut, asked := startedCard(t, d, b), startedCard(t, d, b)
	ops.sessions[cut.SessionID] = protocol.SessionSnapshot{ID: cut.SessionID, WorkspaceID: cut.WorkspaceID, Status: protocol.SessionStatusIdle}
	ops.sessions[asked.SessionID] = protocol.SessionSnapshot{ID: asked.SessionID, WorkspaceID: asked.WorkspaceID, Status: protocol.SessionStatusIdle, LastSequence: 2, LastUserText: "do it"}
	d.Start()
	d.Close()
	got, err := d.Card(cut.ID)
	if err != nil || got.Status != protocol.BoardTodo || got.Error == "" || got.Started() || got.SessionID != "" {
		t.Errorf("the card is still %s with %q, %v", got.Status, got.Error, err)
	}
	if !slices.Equal(ops.archived, []string{cut.WorkspaceID}) {
		t.Errorf("archived %v, want the workspace %s that nothing was done in", ops.archived, cut.WorkspaceID)
	}
	if got, err := d.Card(asked.ID); err != nil || got.Status != protocol.BoardInProgress {
		t.Errorf("the card whose session was asked is %s with %q, %v", got.Status, got.Error, err)
	}
}

// A turn that somebody stopped did not finish the card.
func TestAStoppedTurnDoesNotFinishACard(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	c := startedCard(t, d, b)
	ops.replies[c.SessionID] = "I will begin with the tests."
	d.TurnSettled(session.TurnSettled{Session: ops.sessions[c.SessionID], Canceled: true})
	if got, err := d.Card(c.ID); err != nil || got.Status != protocol.BoardInProgress {
		t.Fatalf("a stopped card is %s with %q, %v", got.Status, got.LastMessage, err)
	}
}
