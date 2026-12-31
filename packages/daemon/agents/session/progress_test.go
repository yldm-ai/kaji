//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProgressAfterAMessage(t *testing.T) {
	blocked := func() *liveSession {
		p, err := (*protocol.SessionProgress)(nil).Apply(protocol.SessionProgressReport{Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedInput, Text: "x"}}}, wallNow())
		if err != nil {
			t.Fatal(err)
		}
		return &liveSession{snap: protocol.SessionSnapshot{Progress: p}}
	}
	from := func(kind string) *protocol.SessionMessageSource { return &protocol.SessionMessageSource{Kind: kind} }
	for _, c := range []struct {
		name     string
		src      *protocol.SessionMessageSource
		sentFor  string
		answered bool
	}{
		{"the user", nil, "", true},
		{"the user to the whole swarm", nil, protocol.SentForSwarm, true},
		{"another session", from(protocol.SessionMessageKindMessage), "", true},
		{"a session on another host", nil, "server/se-1", true},
		{"the parent's answer", from(protocol.SessionMessageKindReply), "", true},
		{"a pull request digest", nil, protocol.SentForDaemon, false},
		{"a heartbeat", nil, protocol.ScheduleRunSource("run-1"), false},
		{"a child that finished", from(protocol.SessionMessageKindNotification), "", false},
		{"the next goal turn", from(protocol.SessionMessageKindGoal), "", false},
	} {
		la := blocked()
		la.resumeProgressLocked(c.src, c.sentFor)
		if answered := la.snap.Progress.NeedsSince() == nil; answered != c.answered {
			t.Errorf("%s: answered = %v, want %v", c.name, answered, c.answered)
		}
	}
}

// What waits in the queue of a running session answers what it needs only when a person or a session sent it, and an answered question leaves the credentials that are still missing.
func TestAnswersReachTheNeedsOfARunningSession(t *testing.T) {
	m, _ := newTestManager(t)
	ag, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, err := m.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	needs := func(kinds ...string) {
		t.Helper()
		var list []protocol.SessionNeed
		for _, k := range kinds {
			list = append(list, protocol.SessionNeed{Kind: k, Text: k})
		}
		if _, err := m.ReportProgress(protocol.SessionProgressReport{SessionID: ag.ID, Needs: list}); err != nil {
			t.Fatal(err)
		}
	}
	left := func(what string, want int) {
		t.Helper()
		a, _ := m.Get(ag.ID)
		got := 0
		if a.Progress != nil {
			got = len(a.Progress.Needs)
		}
		if got != want {
			t.Errorf("%s: %d needs left, want %d", what, got, want)
		}
	}
	la.mu.Lock()
	la.snap.Status = protocol.SessionStatusRunning
	la.mu.Unlock()
	needs(protocol.NeedApproval)
	if _, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "done"}, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindNotification}); err != nil {
		t.Fatal(err)
	}
	left("a notification", 1)
	if _, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Approved"}, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage}); err != nil {
		t.Fatal(err)
	}
	left("a queued reply", 0)

	for _, answered := range []bool{false, true} {
		needs(protocol.NeedApproval, protocol.NeedCredentials)
		la.mu.Lock()
		la.snap.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q"}}
		la.mu.Unlock()
		m.clearPendingQuestion(la, "q", answered)
		left("a question", map[bool]int{false: 2, true: 1}[answered])
	}
}
