//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRestartHoldQueuesPromptsUntilReleased(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurns(true)
	if !mgr.TurnsHeld() {
		t.Fatal("the hold is not in effect")
	}
	snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello while holding"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status == protocol.SessionStatusRunning || len(snap.QueuedMessages) != 1 {
		t.Fatalf("held prompt: status %s, queue %d; want idle with one queued", snap.Status, len(snap.QueuedMessages))
	}
	mgr.HoldTurns(false)
	waitFor(t, "the held prompt to run", func() bool {
		s, _ := mgr.Get(ag.ID)
		return len(s.QueuedMessages) == 0 && s.Status == protocol.SessionStatusIdle && s.LastUserText == "hello while holding"
	})
}

func TestRestartHoldKeepsQueueAfterTurnEndsAndSurvivesRestart(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "run shell check with permission"})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	mgr.HoldTurns(true)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "next step"}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: perm.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	// The turn ended under the hold: the queued prompt waits instead of starting.
	time.Sleep(100 * time.Millisecond)
	if s, _ := mgr.Get(ag.ID); s.Status == protocol.SessionStatusRunning || len(s.QueuedMessages) != 1 {
		t.Fatalf("after the turn: status %s, queue %d; want idle with one queued", s.Status, len(s.QueuedMessages))
	}

	// The daemon restarts during the hold: a new manager on the same store starts what the previous one held.
	next, err := NewManager(mgr.store, mgr.registry)
	if err != nil {
		t.Fatal(err)
	}
	next.ResumeHeldTurns()
	waitFor(t, "the held prompt to run after the restart", func() bool {
		s, _ := next.Get(ag.ID)
		return len(s.QueuedMessages) == 0 && s.Status == protocol.SessionStatusIdle && s.LastUserText == "next step"
	})
	if ids, err := mgr.store.TakeRestartHeldSessions(); err != nil || len(ids) != 0 {
		t.Fatalf("held sessions left after resuming: %v, %v", ids, err)
	}
}

// A prompt held for a restart does not start in a session that was archived meanwhile, also not in the next daemon. It starts when the session comes back.
func TestRestartHoldStartsNothingInAnArchivedSession(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurns(true)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "held"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}
	waits := func(m *Manager, when string) {
		t.Helper()
		if s, _ := m.Get(ag.ID); !s.Archived || s.Status == protocol.SessionStatusRunning || len(s.QueuedMessages) != 1 {
			t.Fatalf("%s: archived %v, status %s, queue %d; want an idle archived session with one queued", when, s.Archived, s.Status, len(s.QueuedMessages))
		}
	}
	mgr.HoldTurns(false)
	waits(mgr, "after the hold")

	next, err := NewManager(mgr.store, mgr.registry)
	if err != nil {
		t.Fatal(err)
	}
	next.ResumeHeldTurns()
	waits(next, "after a restart")

	if _, err := next.Archive(ag.ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the held prompt to run once the session is back", func() bool {
		s, _ := next.Get(ag.ID)
		return len(s.QueuedMessages) == 0 && s.Status == protocol.SessionStatusIdle && s.LastUserText == "held"
	})
	if ids, err := next.store.RestartHeldSessions(); err != nil || len(ids) != 0 {
		t.Fatalf("held sessions left: %v, %v", ids, err)
	}
}

// Reloading an archived session brings it back like undoing the archive: with its side chats and with what waited in it.
func TestReloadOfAnArchivedSessionStartsTheHeldPrompt(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurns(true)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "held"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurns(false)
	if _, _, err := mgr.Reload(t.Context(), ag.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := mgr.Get(side.ID); s.Archived {
		t.Error("the side chat stayed archived")
	}
	waitFor(t, "the held prompt to run once the session is back", func() bool {
		s, _ := mgr.Get(ag.ID)
		return !s.Archived && len(s.QueuedMessages) == 0 && s.Status == protocol.SessionStatusIdle && s.LastUserText == "held"
	})
}

// A session that comes back while the hold is still in effect goes on waiting for its end.
func TestRestartHoldOutlivesAnUndoneArchive(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr.HoldTurns(true)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "held"}); err != nil {
		t.Fatal(err)
	}
	for _, archived := range []bool{true, false} {
		if _, err := mgr.Archive(ag.ID, archived); err != nil {
			t.Fatal(err)
		}
	}
	if s, _ := mgr.Get(ag.ID); len(s.QueuedMessages) != 1 {
		t.Fatalf("the prompt did not wait for the end of the hold: %+v", s)
	}
	mgr.HoldTurns(false)
	waitFor(t, "the held prompt to run", func() bool {
		s, _ := mgr.Get(ag.ID)
		return len(s.QueuedMessages) == 0 && s.Status == protocol.SessionStatusIdle && s.LastUserText == "held"
	})
}
