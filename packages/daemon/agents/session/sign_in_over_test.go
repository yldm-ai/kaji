//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const loginReply = "say:The command waits. Open https://github.com/login/device and enter the code 7F3A-91BC."

// waitsForCode returns a session at rest beside a sign-in whose code somebody has to confirm, and its reporter.
func waitsForCode(t *testing.T) (*Manager, *sessionReporter) {
	t.Helper()
	mgr, _ := newRewindTestManager(t, &loginProvider{recordingProvider{id: "alpha"}})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	runToEnd(t, mgr, ag.ID, loginReply)
	r := &sessionReporter{m: mgr, sessionID: ag.ID, provider: "alpha"}
	r.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "b1", Kind: protocol.BackgroundWorkKindShell, Command: "gh auth login"}})
	la, err := mgr.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	mgr.NoteTrailingAsk(ag.ID, la.lastTurnID)
	if s, _ := mgr.Get(ag.ID); s.Progress.PendingCode() != "7F3A-91BC" || protocol.SessionHookState(s) != protocol.HookStateWaiting {
		t.Fatalf("beside its sign-in: %s, %+v", protocol.SessionHookState(s), s.Progress)
	}
	return mgr, r
}

// Once the sign-in is over nobody is asked for its code again. An agent that does not hear of it by itself needs a message.
func TestAnEndedSignInAsksForNoCode(t *testing.T) {
	mgr, r := waitsForCode(t)
	r.OnBackgroundWork(nil)
	if s, _ := mgr.Get(r.sessionID); s.Progress.PendingCode() != "" {
		t.Fatalf("the used code is asked for: %+v", s.Progress)
	}
	var s protocol.SessionSnapshot
	for deadline := time.Now().Add(10 * time.Second); s.Progress.NeedsSince() == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nobody is asked to write to the session")
		}
		s, _ = mgr.Get(r.sessionID)
	}
	if protocol.SessionHookState(s) != protocol.HookStateBlocked || s.Progress.PendingCode() != "" {
		t.Fatalf("state %s, %+v", protocol.SessionHookState(s), s.Progress)
	}
	if s = runToEnd(t, mgr, r.sessionID, "go on"); protocol.SessionHookState(s) != protocol.HookStateDone {
		t.Fatalf("after the message: %s, %+v", protocol.SessionHookState(s), s.Progress)
	}
}

// Claude Code goes on by itself when its command ends, so nobody has to write to it, also when it does so late.
func TestAnAgentThatGoesOnAfterItsSignInNeedsNothing(t *testing.T) {
	for _, when := range []string{"at once", "late", "before the end of the command is heard"} {
		t.Run(when, func(t *testing.T) {
			mgr, r := waitsForCode(t)
			heardLater := when == "before the end of the command is heard"
			if !heardLater {
				r.OnBackgroundWork(nil)
			}
			if when == "late" {
				time.Sleep(signInOverGrace + 300*time.Millisecond)
			}
			_, sink, done, ok := r.StartAutonomousTurn()
			if !ok {
				t.Fatal("no turn")
			}
			if heardLater {
				r.OnBackgroundWork(nil)
			}
			sink.OnAssistantDelta("Signed in. Everything is done.")
			done(providers.TurnResult{}, nil)
			la, err := mgr.liveSession(r.sessionID)
			if err != nil {
				t.Fatal(err)
			}
			mgr.NoteTrailingAsk(r.sessionID, la.lastTurnID)
			time.Sleep(signInOverGrace + 300*time.Millisecond)
			if s, _ := mgr.Get(r.sessionID); protocol.SessionHookState(s) != protocol.HookStateDone {
				t.Fatalf("state %s, %+v", protocol.SessionHookState(s), s.Progress)
			}
		})
	}
}

// A restart of the daemon that ends the sign-in makes its code worthless too.
func TestARestartEndsTheCodeOfASignIn(t *testing.T) {
	mgr, r := waitsForCode(t)
	a, _ := mgr.Get(r.sessionID)
	kept := a
	settleRecoveredRuntime(&kept, true)
	if kept.Progress.PendingCode() == "" {
		t.Error("the code of a sign-in that goes on in its worker is gone")
	}
	settleRecoveredRuntime(&a, false)
	if a.Progress.PendingCode() != "" || a.Progress.NeedsSince() == nil || len(a.EndedWork) != 1 {
		t.Errorf("after the restart: %+v, ended %v", a.Progress, a.EndedWork)
	}
}
