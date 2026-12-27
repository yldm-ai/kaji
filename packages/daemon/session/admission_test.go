//go:build !js

package session

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestARestartedSessionWaitsForItsAdmission(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider()}
	m, id := afterRestart(t, p, protocol.SessionSnapshot{ID: "se-cut", Status: protocol.SessionStatusIdle}, false), "se-cut"
	var open atomic.Bool
	m.SetAdmission(func(protocol.SessionSnapshot, bool) string {
		if open.Load() {
			return ""
		}
		return "no room"
	})
	mark := func() {
		t.Helper()
		la, _ := m.lookup(id)
		la.mu.Lock()
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{resumeOnStartupLabel: "true"})
		la.mu.Unlock()
	}
	rows := func() int64 { s, _ := m.Get(id); return s.LastSequence }

	mark()
	before := rows()
	if n := m.ResumeRecoveredSessions(""); n != 0 || m.HeldBack() != 1 || rows() != before {
		t.Fatalf("%d sessions went on and %d wait, want one that waits", n, m.HeldBack())
	}
	if s, _ := m.Get(id); s.Labels[resumeOnStartupLabel] != "true" {
		t.Fatal("the next daemon would not go on with the session")
	}
	open.Store(true)
	m.RetryHeldBack()
	if m.HeldBack() != 0 || rows() == before {
		t.Fatalf("the session did not go on once there was room")
	}
	waitTurnFinished(t, m, id)

	// A prompt takes the place of the continuation.
	open.Store(false)
	mark()
	m.ResumeRecoveredSessions("")
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "Hello"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, m, id)
	if n := m.HeldBack(); n != 0 {
		t.Errorf("%d sessions wait although a prompt has run", n)
	}
	before = rows()
	open.Store(true)
	m.RetryHeldBack()
	time.Sleep(50 * time.Millisecond)
	if s, _ := m.Get(id); s.Labels[resumeOnStartupLabel] != "" || rows() != before {
		t.Error("the session went on although a prompt had started it")
	}
}
