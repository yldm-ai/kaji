//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func quietNow(m *Manager, id string) bool {
	snap, _ := m.Get(id)
	return snap.QuietSince != nil
}

// A turn from which nothing comes is shown as quiet, with and without a limit that would end it, until something comes again.
func TestAQuietTurnIsShown(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 0)
	mgr.stall.quiet = 30 * time.Millisecond
	pushed := make(chan protocol.SessionSnapshot, 100)
	t.Cleanup(mgr.Subscribe("test", Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		select {
		case pushed <- a:
		default:
		}
	}}))
	ag := createStallSession(t, mgr)
	before := time.Now()
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	if quietNow(mgr, ag.ID) {
		t.Fatal("quiet from the start")
	}
	waitFor(t, "the turn to be quiet", func() bool { return quietNow(mgr, ag.ID) })
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusRunning || snap.QuietSince.Before(before.Add(-time.Second)) || snap.QuietSince.After(time.Now()) || protocol.SessionActivity(snap) != protocol.ActivityQuiet {
		t.Fatalf("status %s, quiet since %v", snap.Status, snap.QuietSince)
	}
	for told := false; !told; {
		select {
		case a := <-pushed:
			told = a.QuietSince != nil
		case <-time.After(5 * time.Second):
			t.Fatal("the clients were not told")
		}
	}

	mgr.stall.mu.Lock()
	mgr.stall.quiet = time.Hour
	mgr.stall.mu.Unlock()
	mgr.noteTurnProgress(ag.ID)
	waitFor(t, "the mark to go", func() bool { return !quietNow(mgr, ag.ID) })
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
}

func TestTheEndOfAQuietTurnTakesTheMark(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 0)
	mgr.stall.quiet = 20 * time.Millisecond
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	waitFor(t, "the turn to be quiet", func() bool { return quietNow(mgr, ag.ID) })
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	time.Sleep(50 * time.Millisecond)
	if quietNow(mgr, ag.ID) {
		t.Fatal("still quiet after the turn")
	}
}

// Whoever waits for the user is not quiet, however long that takes.
func TestATurnThatAsksIsNotQuiet(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 0)
	mgr.stall.quiet = 40 * time.Millisecond
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "ask"})
	waitPendingPermission(t, mgr, ag.ID)
	time.Sleep(200 * time.Millisecond)
	if quietNow(mgr, ag.ID) {
		t.Fatal("quiet while it waits for the user")
	}
}

// Neither is a turn that waits for another session with Kaji's own tool.
func TestATurnThatWaitsForASessionIsNotQuiet(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 0)
	mgr.stall.quiet = 40 * time.Millisecond
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang for a session"})
	waitFor(t, "the tool to run", func() bool { snap, _ := mgr.Get(ag.ID); return snap.Activity == protocol.ActivityWaiting })
	time.Sleep(200 * time.Millisecond)
	if snap, _ := mgr.Get(ag.ID); snap.QuietSince != nil || protocol.SessionActivity(snap) != protocol.ActivityWaiting {
		t.Errorf("quiet since %v, activity %q", snap.QuietSince, protocol.SessionActivity(snap))
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
}
