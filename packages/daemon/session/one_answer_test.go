//go:build !js

package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Kaji and a chat can answer the same request at the same moment. One answer counts, and only it is reported as taken.
func TestOneAnswerCounts(t *testing.T) {
	m, _ := newTestManager(t)
	ag, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, err := m.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 200 {
		out := make(chan protocol.PermissionDecision, 1)
		go func() {
			r, _ := m.askPermission(t.Context(), la, protocol.SessionPermissionRequest{ID: "p", SessionID: ag.ID, ToolName: "Bash", Command: "ls"})
			out <- r.Decision
		}()
		for snap, _ := m.Get(ag.ID); len(snap.PendingPermissions) == 0; snap, _ = m.Get(ag.ID) {
			time.Sleep(100 * time.Microsecond)
		}
		var mu sync.Mutex
		var taken []protocol.PermissionDecision
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, d := range []protocol.PermissionDecision{protocol.PermissionAllowOnce, protocol.PermissionDeny, protocol.PermissionAllowOnce, protocol.PermissionDeny} {
			wg.Go(func() {
				<-start
				if m.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: "p", Decision: d}) == nil {
					mu.Lock()
					taken = append(taken, d)
					mu.Unlock()
				}
			})
		}
		close(start)
		wg.Wait()
		if got := <-out; len(taken) != 1 || taken[0] != got {
			t.Fatalf("the agent got %s, and these were told that theirs counts: %v", got, taken)
		}
	}
}

// A question that ran out of time is over for everybody: no window shows it any more, and an answer that comes late is refused.
func TestAQuestionEndsWithItsTime(t *testing.T) {
	m, _ := newTestManager(t)
	ag, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, err := m.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	q := protocol.SessionQuestionRequest{ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which one?", OptionsOnly: true, Options: []protocol.SessionQuestionOption{{Label: "Allow"}, {Label: "Deny"}}}}}
	if ans, err := m.requestQuestion(ctx, la, &managerSink{mgr: m, la: la, sessionID: ag.ID, turnID: "t1"}, q); !errors.Is(err, context.DeadlineExceeded) || ans.Approved {
		t.Fatalf("answer = %+v, %v", ans, err)
	}
	if snap, _ := m.Get(ag.ID); len(snap.PendingQuestions) != 0 || snap.AttentionRequired {
		t.Errorf("still asks %+v", snap.PendingQuestions)
	}
	if m.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: ag.ID, QuestionID: "q", Approved: true, Answers: map[string]string{"Which one?": "Allow"}}) == nil {
		t.Error("a late answer counts")
	}
}

// Stopping a turn ends its requests at that moment, not only when the turn has noticed. An answer given in between would be reported as taken and never reach the agent.
func TestAStoppedTurnTakesNoAnswer(t *testing.T) {
	m, _ := newTestManager(t)
	ag, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, err := m.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	sink := &managerSink{mgr: m, la: la, sessionID: ag.ID, turnID: "t1"}
	for range 200 {
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = m.askPermission(ctx, la, protocol.SessionPermissionRequest{ID: "p", SessionID: ag.ID, ToolName: "Bash", Command: "ls"})
		})
		wg.Go(func() {
			_, _ = m.requestQuestion(ctx, la, sink, protocol.SessionQuestionRequest{ID: "q", Kind: "question", Open: true, Questions: []protocol.SessionQuestionItem{{Question: "Which one?"}}})
		})
		for snap, _ := m.Get(ag.ID); len(snap.PendingPermissions) == 0 || len(snap.PendingQuestions) == 0; snap, _ = m.Get(ag.ID) {
			time.Sleep(100 * time.Microsecond)
		}
		cancel()
		if m.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: "p", Decision: protocol.PermissionAllowOnce}) == nil {
			t.Fatal("an approval counts after the stop")
		}
		if m.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: ag.ID, QuestionID: "q", Approved: true, Answers: map[string]string{"Which one?": "This"}}) == nil {
			t.Fatal("an answer counts after the stop")
		}
		wg.Wait()
	}
	if snap, _ := m.Get(ag.ID); len(snap.PendingPermissions)+len(snap.PendingQuestions) != 0 || snap.AttentionRequired {
		t.Errorf("still asks %+v, %+v", snap.PendingPermissions, snap.PendingQuestions)
	}
}
