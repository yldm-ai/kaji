//go:build !js

package session

import (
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
