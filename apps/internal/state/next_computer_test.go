//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The devices and the watched pull requests that the computer before lists late are not those of the next one.
func TestListsOfTheComputerBeforeStayThere(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgDaemonClientsListReq, protocol.ConnectedClientsSnapshot{Sessions: []protocol.ConnectedClient{{SessionID: "phone"}}})
	d.reply(protocol.MsgChangeRequestWatchListReq, []protocol.ChangeRequestWatch{{SessionID: "session-a"}})
	cl := s.Client()
	next := func(now bool) func() {
		return func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.client = nil
			if now {
				s.client = cl
			}
		}
	}
	for _, kind := range []string{protocol.MsgDaemonClientsListReq, protocol.MsgChangeRequestWatchListReq} {
		next(true)()
		answerAfter(app, d, kind, func() { app.Post(func() { s.afterHostConnected(cl) }) }, next(false))
		if kind == protocol.MsgDaemonClientsListReq && len(s.ConnectedClients.GetUntracked()) != 0 {
			t.Error("the next computer lists the devices of the one before")
		}
		if kind == protocol.MsgChangeRequestWatchListReq && len(s.Shell.ChangeRequestWatches.GetUntracked()) != 0 {
			t.Error("the next computer watches the pull requests of the one before")
		}
	}
}

// The question whether to end a process goes with the computer it runs on.
func TestEndingAProcessIsNotAskedOfTheNextComputer(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	app.Post(func() {
		s.RemoteSessions.Set(map[string]RemoteHost{"far": {ID: "far"}})
		s.Resources.ConfirmEnd(protocol.ResourceUsage{ID: "terminal-here", Name: "vite", PID: 42})
	})
	app.Settle()
	go s.ConnectHost(HostEntry{ID: "far", Name: "Far", URL: "ws://127.0.0.1:1/ws"})
	app.WaitUntil(5*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "far" })
	if u := s.Resources.EndTarget.GetUntracked(); u != nil {
		t.Errorf("asks whether to end %s, which runs on the computer before", u.Name)
	}
}

// A computer that refuses to list its terminals is asked less and less often, and shows them once it lists them again.
func TestRefusedTerminalsAreAskedForLessOften(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.fail("no such workspace", protocol.MsgTerminalListReq)
	d.reply(protocol.MsgTerminalListReq, []protocol.TerminalInfo{})
	app.Post(func() {
		s.mu.Lock()
		s.clientHostID = s.ActiveHostID.GetUntracked()
		s.mu.Unlock()
		s.SelectedWorkspaceID.Set("a")
		s.ShowTerminals()
	})
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgTerminalListReq) >= 1 })
	time.Sleep(3 * time.Second)
	if n := d.times(protocol.MsgTerminalListReq); n > 5 {
		t.Errorf("asked %d times within 3 seconds", n)
	}
	d.mu.Lock()
	delete(d.fails, protocol.MsgTerminalListReq)
	d.mu.Unlock()
	app.WaitUntil(15*time.Second, func() bool { return s.TerminalDesk.GetUntracked() != nil })
}
