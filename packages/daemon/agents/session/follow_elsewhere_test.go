//go:build !js

package session

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// followedFar returns a lead that follows its subagent on another host, which answers with the replies the test gives.
func followedFar(t *testing.T) (*Manager, *scriptedProvider, *store.Store, *farHost, store.RemoteSubagent) {
	t.Helper()
	m, sp, st := newOrchestrationManager(t)
	m.orch.remotePoll = time.Millisecond
	host := &farHost{}
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Session: protocol.SessionSnapshot{ID: "se-far", Status: protocol.SessionStatusRunning}}, nil
	})
	m.SetHostID("kaji-here")
	m.SetRemoteSessions(host)
	lead := createChild(t, m, "", "Lead")
	sub := store.RemoteSubagent{ServerID: "kaji-far", HostName: "Studio", SessionID: "se-far", LeadSessionID: lead.ID, Title: "Alpha", CreatedAt: time.Now().UTC()}
	if err := errors.Join(m.StartElsewhere(sub), m.StartedElsewhere(sub, sub.ServerID, nil)); err != nil {
		t.Fatal(err)
	}
	m.FollowElsewhere(lead.ID, sub.Ref())
	return m, sp, st, host, sub
}

func farEnd(turnID, text string) func() (protocol.WaitForFinishResponse, error) {
	return func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TurnID: turnID, LastMessage: text, Session: protocol.SessionSnapshot{ID: "se-far", Title: "Alpha", Status: protocol.SessionStatusIdle}}, nil
	}
}

// The wait for a subagent on another host outlives the daemon.
func TestAFollowedSubagentElsewhereSurvivesARestart(t *testing.T) {
	m, sp, st, host, sub := followedFar(t)
	waitFor(t, "a question", func() bool { return host.asked.Load() > 1 })
	if w := m.waitsFor(sub.LeadSessionID, false); w == nil || len(w.SessionIDs) != 1 || w.SessionIDs[0] != sub.Ref() {
		t.Fatalf("the lead waits for %+v", w)
	}
	for _, s := range m.FinishSubscriptions(sub.LeadSessionID) {
		// The daemon that ends takes its questions with it.
		m.orch.mu.Lock()
		m.orch.deleteSubLocked(s.ID)
		m.orch.mu.Unlock()
	}

	next := newDaemon(t, st, sp)
	next.orch.remotePoll = time.Millisecond
	host.answer(farEnd("turn-1", "far result"))
	next.SetRemoteSessions(host)
	waitFor(t, "the report", func() bool { return len(sp.requestsFor(sub.LeadSessionID)) == 1 })
	if got := sp.requestsFor(sub.LeadSessionID)[0].Prompt; !strings.Contains(got, "Session "+sub.Ref()+" (Alpha) finished.") || !strings.Contains(got, "far result") || strings.Contains(got, "branch") {
		t.Fatalf("report: %s", got)
	}
	waitFor(t, "the subscription to end", func() bool { left, err := st.ListFinishSubscriptions(); return err == nil && len(left) == 0 })
}

// As with a child here, a usage limit is told once, and the end after the reset too.
func TestASubagentElsewhereAtItsLimitReportsItsRealEnd(t *testing.T) {
	m, sp, _, host, sub := followedFar(t)
	reset := time.Now().Add(time.Hour)
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TurnID: "turn-1", Session: protocol.SessionSnapshot{ID: "se-far", Title: "Alpha", Status: protocol.SessionStatusError, LastError: "limit", UsageLimit: &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &reset}}}, nil
	})
	waitFor(t, "the notice", func() bool { return len(sp.requestsFor(sub.LeadSessionID)) == 1 })
	waitSettled(t, m, sub.LeadSessionID)
	asked := host.asked.Load()
	waitFor(t, "more answers", func() bool { return host.asked.Load() > asked+5 })
	if reqs := sp.requestsFor(sub.LeadSessionID); len(reqs) != 1 || !strings.Contains(reqs[0].Prompt, "goes on by itself") {
		t.Fatalf("notices: %+v", reqs)
	}
	host.answer(farEnd("turn-2", "far result"))
	waitFor(t, "the end", func() bool { return len(sp.requestsFor(sub.LeadSessionID)) == 2 })
	if got := sp.requestsFor(sub.LeadSessionID)[1].Prompt; !strings.Contains(got, "far result") {
		t.Fatalf("report: %s", got)
	}
}

// Only the lead of a subagent hears of it, and a stop ends that.
func TestWhoFollowsASubagentElsewhere(t *testing.T) {
	m, _, _, _, sub := followedFar(t)
	other := createChild(t, m, "", "Other")
	m.FollowElsewhere(other.ID, sub.Ref())
	if got := m.FinishSubscriptions(other.ID); len(got) != 0 {
		t.Errorf("another session follows it: %+v", got)
	}
	m.FollowElsewhere(sub.LeadSessionID, sub.Ref())
	if got := m.FinishSubscriptions(sub.LeadSessionID); len(got) != 1 {
		t.Errorf("the lead follows it %d times", len(got))
	}
	m.unfollowElsewhere(sub.LeadSessionID, sub.Ref())
	if got := m.FinishSubscriptions(sub.LeadSessionID); len(got) != 0 {
		t.Errorf("the lead still follows it: %+v", got)
	}
}

// noticesAbout lists the messages about ref that lead was sent or still has in its queue.
func noticesAbout(m *Manager, sp *scriptedProvider, lead, ref string) (texts []string) {
	for _, r := range sp.requestsFor(lead) {
		if strings.Contains(r.Prompt, "Session "+ref+" ") {
			texts = append(texts, r.Prompt)
		}
	}
	snap, _ := m.Get(lead)
	for _, q := range snap.QueuedMessages {
		if q.Source != nil && q.Source.SessionID == ref {
			texts = append(texts, q.Text)
		}
	}
	return texts
}

// askedMore waits until the host has answered several more questions.
func askedMore(t *testing.T, host *farHost) {
	t.Helper()
	asked := host.asked.Load()
	waitFor(t, "more answers", func() bool { return host.asked.Load() > asked+5 })
}

// Between a turn and the next message of its queue a session reads as idle. That is not the end of its work.
func TestATurnBeforeAFollowUpElsewhereIsNotTheEnd(t *testing.T) {
	m, sp, _, host, sub := followedFar(t)
	var n atomic.Int32
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		switch i := n.Add(1); {
		case i == 1:
			return farEnd("turn-1", "first result")()
		case i < 10:
			return protocol.WaitForFinishResponse{TimedOut: true, Session: protocol.SessionSnapshot{ID: "se-far", Status: protocol.SessionStatusRunning}}, nil
		}
		return farEnd("turn-2", "second result")()
	})
	waitFor(t, "the report", func() bool { return len(noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())) > 0 })
	if got := noticesAbout(m, sp, sub.LeadSessionID, sub.Ref()); len(got) != 1 || !strings.Contains(got[0], "second result") {
		t.Fatalf("reports: %q", got)
	}
}

// A host that goes away right after it told of the end leaves that as the news, and so does one that closes the session then.
func TestAHostThatGoesAwayRightAfterTheEnd(t *testing.T) {
	for name, after := range map[string]error{"out of reach": errors.New("no route to host"), "session deleted": errors.New(`session "se-far" not found`)} {
		t.Run(name, func(t *testing.T) {
			m, sp, st, host, sub := followedFar(t)
			var n atomic.Int32
			host.answer(func() (protocol.WaitForFinishResponse, error) {
				if n.Add(1) == 1 {
					return farEnd("turn-1", "far result")()
				}
				return protocol.WaitForFinishResponse{}, after
			})
			waitFor(t, "the report", func() bool { return len(noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())) == 1 })
			if got := noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())[0]; !strings.Contains(got, ") finished.") || !strings.Contains(got, "far result") {
				t.Fatalf("report: %s", got)
			}
			waitFor(t, "the subscription to end", func() bool { left, err := st.ListFinishSubscriptions(); return err == nil && len(left) == 0 })
		})
	}
}

// A lead that was told to wait for a reset hears when nobody waits for it any more, also after a restart.
func TestAResetElsewhereThatIsCalledOff(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	limited := func(waits, archived bool) func() (protocol.WaitForFinishResponse, error) {
		return func() (protocol.WaitForFinishResponse, error) {
			return protocol.WaitForFinishResponse{TurnID: "turn-1", Session: protocol.SessionSnapshot{ID: "se-far", Title: "Alpha", Status: protocol.SessionStatusError, LastError: "limit", Archived: archived, UsageLimit: &protocol.SessionUsageLimit{AutoResume: waits, ResetAt: &reset}}}, nil
		}
	}
	for name, c := range map[string]struct {
		archived, restart, update bool
		want                      string
	}{
		"called off":                 {want: ") errored."},
		"called off after a restart": {restart: true, want: ") errored."},
		"called off after an update": {restart: true, update: true, want: ") errored."},
		"archived":                   {archived: true, want: ") was closed on Studio."},
	} {
		t.Run(name, func(t *testing.T) {
			m, sp, st, host, sub := followedFar(t)
			host.answer(limited(true, false))
			waitFor(t, "the notice", func() bool { return len(noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())) == 1 })
			waitSettled(t, m, sub.LeadSessionID)
			askedMore(t, host)
			if c.update {
				// An older daemon noted only that the lead knows of the turn.
				s := m.FinishSubscriptions(sub.LeadSessionID)[0]
				m.markTurnReported(sub.Ref(), sub.LeadSessionID, s.LaterTurnID)
				s = m.FinishSubscriptions(sub.LeadSessionID)[0]
				s.LaterTurnID = ""
				m.orch.mu.Lock()
				m.orch.deleteSubLocked(s.ID)
				m.orch.mu.Unlock()
				time.Sleep(20 * time.Millisecond)
				if err := st.SaveFinishSubscription(s); err != nil {
					t.Fatal(err)
				}
			}
			if c.restart {
				m = nextDaemon(t, m, sp, st, host, sub)
				askedMore(t, host)
				if got := noticesAbout(m, sp, sub.LeadSessionID, sub.Ref()); len(got) != 1 {
					t.Fatalf("told again after the restart: %q", got)
				}
			}
			host.answer(limited(false, c.archived))
			waitFor(t, "the end", func() bool { return len(noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())) == 2 })
			if got := noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())[1]; !strings.Contains(got, c.want) {
				t.Fatalf("the end: %s", got)
			}
		})
	}
}

// nextDaemon ends the daemon of m with its questions and starts the next one.
func nextDaemon(t *testing.T, m *Manager, sp *scriptedProvider, st *store.Store, host *farHost, sub store.RemoteSubagent) *Manager {
	t.Helper()
	for _, s := range m.FinishSubscriptions(sub.LeadSessionID) {
		m.orch.mu.Lock()
		m.orch.deleteSubLocked(s.ID)
		m.orch.mu.Unlock()
	}
	time.Sleep(20 * time.Millisecond)
	next := newDaemon(t, st, sp)
	next.orch.remotePoll = time.Millisecond
	next.SetRemoteSessions(host)
	return next
}

// A permission request is told once, however often the lead writes to its subagent or its daemon restarts, and not at all once the lead has let go of it.
func TestAPermissionElsewhereIsToldOnce(t *testing.T) {
	m, sp, st, host, sub := followedFar(t)
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Session: protocol.SessionSnapshot{ID: "se-far", Title: "Alpha", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-1", ToolName: "Bash"}}}}, nil
	})
	told := func() int { return len(noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())) }
	waitFor(t, "the notice", func() bool { return told() == 1 })
	waitSettled(t, m, sub.LeadSessionID)

	m.FollowElsewhere(sub.LeadSessionID, sub.Ref())
	askedMore(t, host)
	if n := told(); n != 1 {
		t.Errorf("told %d times after a follow-up", n)
	}
	m = nextDaemon(t, m, sp, st, host, sub)
	askedMore(t, host)
	if n := told(); n != 1 {
		t.Errorf("told %d times after a restart", n)
	}
}

func TestAPermissionElsewhereOfAStoppedSubagent(t *testing.T) {
	m, sp, _, host, sub := followedFar(t)
	sp.gate(sub.LeadSessionID)
	t.Cleanup(func() { sp.release(sub.LeadSessionID) })
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: sub.LeadSessionID, Text: "work"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lead to work", func() bool { return len(sp.requestsFor(sub.LeadSessionID)) == 1 })
	host.answer(func() (protocol.WaitForFinishResponse, error) {
		return protocol.WaitForFinishResponse{TimedOut: true, Session: protocol.SessionSnapshot{ID: "se-far", Title: "Alpha", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-1", ToolName: "Bash"}}}}, nil
	})
	told := func() int { return len(noticesAbout(m, sp, sub.LeadSessionID, sub.Ref())) }
	waitFor(t, "the notice", func() bool { return told() == 1 })
	m.UnsubscribeFinish(sub.LeadSessionID, sub.Ref())
	if n := told(); n != 0 {
		t.Errorf("%d notices still wait for the lead", n)
	}
}

// A placed session can stop at its limit or ask for a permission before its lead follows it.
func TestFollowAPlacedSessionThatStoppedAlready(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for name, c := range map[string]struct {
		is   func(*protocol.SessionSnapshot)
		want string
		left int
	}{
		"at its usage limit": {func(a *protocol.SessionSnapshot) {
			a.Status, a.UsageLimit = protocol.SessionStatusError, &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &reset}
		}, "goes on by itself", 1},
		"at a permission": {func(a *protocol.SessionSnapshot) {
			a.Status, a.PendingPermissions = protocol.SessionStatusRunning, []protocol.SessionPermissionRequest{{ID: "perm-1", ToolName: "Bash"}}
		}, "needs permission", 1},
		"with an error": {func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusError }, "errored", 0},
	} {
		t.Run(name, func(t *testing.T) {
			m, sp, _ := newOrchestrationManager(t)
			lead, child := createChild(t, m, "", "Lead"), createChild(t, m, "", "Placed")
			la, _ := m.lookup(child.ID)
			la.mu.Lock()
			la.snap.LastSequence = 1
			c.is(&la.snap)
			la.mu.Unlock()
			m.FollowPlaced(lead.ID, child.ID)
			waitFor(t, "the notice", func() bool { return len(noticesAbout(m, sp, lead.ID, child.ID)) == 1 })
			if got := noticesAbout(m, sp, lead.ID, child.ID)[0]; !strings.Contains(got, c.want) {
				t.Errorf("the lead heard %s", got)
			}
			if got := len(m.FinishSubscriptions(lead.ID)); got != c.left {
				t.Errorf("%d subscriptions are left, want %d", got, c.left)
			}
		})
	}
}
