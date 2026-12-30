//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// archivedWhileRunning returns a session that was archived during its first turn, which goes on until the provider releases it, with "next" waiting behind that turn.
func archivedWhileRunning(t *testing.T) (*Manager, *scriptedProvider, string) {
	t.Helper()
	mgr, sp, _ := newOrchestrationManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(ag.ID)
	for _, text := range []string{"first", "next"} {
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	<-sp.started
	if _, err := mgr.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}
	return mgr, sp, ag.ID
}

func prompts(sp *scriptedProvider, sessionID string) []string {
	var out []string
	for _, r := range sp.requestsFor(sessionID) {
		out = append(out, r.Prompt)
	}
	return out
}

// waitQueued waits for the end of the running turn and then a little longer, and expects that the only prompt so far was the first one.
func waitQueued(t *testing.T, mgr *Manager, sp *scriptedProvider, sessionID string, queued int) {
	t.Helper()
	waitSession(t, mgr, sessionID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusIdle || len(sp.requestsFor(sessionID)) > 1
	})
	time.Sleep(50 * time.Millisecond)
	if s, _ := mgr.Get(sessionID); !s.Archived || len(s.QueuedMessages) != queued || len(prompts(sp, sessionID)) != 1 {
		t.Fatalf("archived %v, %d queued, prompts %q; want an archived session with %d queued after its first prompt", s.Archived, len(s.QueuedMessages), prompts(sp, sessionID), queued)
	}
}

// A session archived during a turn does not start what waits behind that turn, whose worktree may be gone by then. It starts when the session comes back, also in the next daemon.
func TestTheEndOfATurnStartsNothingInAnArchivedSession(t *testing.T) {
	back := map[string]func(*testing.T, *Manager, string) *Manager{
		"undone": func(t *testing.T, mgr *Manager, id string) *Manager {
			if _, err := mgr.Archive(id, false); err != nil {
				t.Fatal(err)
			}
			return mgr
		},
		"reloaded": func(t *testing.T, mgr *Manager, id string) *Manager {
			if _, _, err := mgr.Reload(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			return mgr
		},
		"undone after a restart": func(t *testing.T, mgr *Manager, id string) *Manager {
			next, err := NewManager(mgr.store, mgr.registry)
			if err != nil {
				t.Fatal(err)
			}
			next.ResumeHeldTurns()
			if s, _ := next.Get(id); len(s.QueuedMessages) != 1 || s.Status != protocol.SessionStatusIdle {
				t.Fatalf("the next daemon started the prompt: %+v", s)
			}
			if _, err := next.Archive(id, false); err != nil {
				t.Fatal(err)
			}
			return next
		},
	}
	for name, bring := range back {
		t.Run(name, func(t *testing.T) {
			mgr, sp, id := archivedWhileRunning(t)
			sp.release(id)
			waitQueued(t, mgr, sp, id, 1)
			mgr = bring(t, mgr, id)
			waitSettled(t, mgr, id)
			if got := prompts(sp, id); len(got) != 2 || got[1] != "next" {
				t.Fatalf("prompts = %q", got)
			}
		})
	}
}

// Who speaks to an archived session, or sends what waits in it, wants it to work.
func TestAnArchivedSessionThatIsSpokenToRunsItsQueue(t *testing.T) {
	for name, act := range map[string]func(*Manager, string) error{
		"a message": func(mgr *Manager, id string) error {
			_, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "one more"})
			return err
		},
		"sent now": func(mgr *Manager, id string) error {
			s, _ := mgr.Get(id)
			_, err := mgr.PromoteQueuedMessageNow(id, s.QueuedMessages[0].ID)
			return err
		},
		"undone before the turn ended": func(mgr *Manager, id string) error {
			_, err := mgr.Archive(id, false)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			mgr, sp, id := archivedWhileRunning(t)
			if err := act(mgr, id); err != nil {
				t.Fatal(err)
			}
			sp.release(id)
			waitSettled(t, mgr, id)
			if got := prompts(sp, id); len(got) < 2 || got[1] != "next" {
				t.Fatalf("prompts = %q", got)
			}
		})
	}
}

// The next daemon does not know whether somebody spoke to the session since, so a turn that outlived the daemon starts nothing either.
func TestATurnThatOutlivesTheDaemonStartsNothingInAnArchivedSession(t *testing.T) {
	mgr, sp, id := archivedWhileRunning(t)
	next, err := NewManager(mgr.store, mgr.registry)
	if err != nil {
		t.Fatal(err)
	}
	la, _ := next.lookup(id)
	la.mu.Lock()
	la.snap.Status, la.snap.ActiveTurnID = protocol.SessionStatusRunning, "turn-kept"
	la.mu.Unlock()
	next.finishTurn(la, "turn-kept", &providers.TurnResult{}, nil)
	waitQueued(t, next, sp, id, 1)
	sp.release(id)
}

// A compaction or a rewind that ends in an archived session starts nothing either.
func TestOtherEndsStartNothingInAnArchivedSession(t *testing.T) {
	t.Run("rewind", func(t *testing.T) {
		mgr, sp, id := archivedWhileRunning(t)
		la, _ := mgr.lookup(id)
		la.mu.Lock()
		la.rewinding = true
		la.mu.Unlock()
		sp.release(id)
		waitSession(t, mgr, id, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
		mgr.endRewind(la)
		waitQueued(t, mgr, sp, id, 1)
	})
	t.Run("compaction", func(t *testing.T) {
		p := &overflowProvider{MockProvider: fastMock()}
		mgr := newCompactionManager(t, p)
		ag := createSession(t, mgr, "overflow-test", "hello")
		waitSettled(t, mgr, ag.ID)
		if _, err := mgr.Compact(protocol.SessionCompactRequest{SessionID: ag.ID}); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "next"}); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Archive(ag.ID, true); err != nil {
			t.Fatal(err)
		}
		waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
		time.Sleep(50 * time.Millisecond)
		if s, _ := mgr.Get(ag.ID); len(s.QueuedMessages) != 1 || s.CompactionCount != 1 {
			t.Fatalf("%d queued after %d compactions", len(s.QueuedMessages), s.CompactionCount)
		}
		if _, err := mgr.Archive(ag.ID, false); err != nil {
			t.Fatal(err)
		}
		waitSettled(t, mgr, ag.ID)
		if got, _ := p.received(); len(got) != 2 {
			t.Fatalf("prompts = %q", got)
		}
	})
}
