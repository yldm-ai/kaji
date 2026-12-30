//go:build !js

package session

import (
	"errors"
	"strings"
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
