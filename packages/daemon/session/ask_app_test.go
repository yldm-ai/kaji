//go:build !js

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAskApp(t *testing.T) {
	t.Parallel()
	m, _ := newTestManager(t)
	ag, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeAuto}})
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		decision protocol.PermissionDecision
		err      error
	}
	ask := func() (string, chan answer) {
		t.Helper()
		out := make(chan answer, 1)
		go func() {
			d, err := m.AskApp(t.Context(), ag.ID, protocol.ComputerApp{ID: "com.apple.mail", Name: "Mail"})
			out <- answer{d, err}
		}()
		for range 500 {
			if snap, _ := m.Get(ag.ID); len(snap.PendingPermissions) == 1 {
				p := snap.PendingPermissions[0]
				if p.App == nil || p.App.ID != "com.apple.mail" || p.ToolName != "Mail" {
					t.Fatalf("asks %+v", p)
				}
				return p.ID, out
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the user is not asked")
		return "", nil
	}

	// "Always" is about the app and leaves no rule for a tool.
	id, out := ask()
	if err := m.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: id, Decision: protocol.PermissionAllowAlways}); err != nil {
		t.Fatal(err)
	}
	if got := <-out; got.err != nil || got.decision != protocol.PermissionAllowAlways {
		t.Fatalf("answered %+v", got)
	}
	if snap, _ := m.Get(ag.ID); len(snap.PermissionRules) != 0 || len(snap.PendingPermissions) != 0 {
		t.Fatalf("rules %+v, pending %+v", snap.PermissionRules, snap.PendingPermissions)
	}

	// The end of a turn takes the card away; the call that asked must not wait on.
	_, out = ask()
	la, err := m.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	la.mu.Lock()
	la.snap.PendingPermissions = nil
	la.mu.Unlock()
	select {
	case got := <-out:
		if got.decision != protocol.PermissionDeny || got.err == nil || !strings.Contains(got.err.Error(), "turn ended") {
			t.Fatalf("after the turn: %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waits after the turn")
	}
}
