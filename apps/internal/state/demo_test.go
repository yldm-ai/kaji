package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func demoLists(s *AppState) (hosts, sessions int) {
	return len(s.Hosts.GetUntracked()), len(s.Sessions.GetUntracked())
}

func TestDemoStartsAndLeavesNothing(t *testing.T) {
	s, app := startSavedPhone(t, "")
	app.Post(s.StartDemo)
	app.WaitUntil(20*time.Second, func() bool { return len(s.Sessions.GetUntracked()) == 4 })
	if !s.InDemo() || s.ConnStatus.GetUntracked() != "connected" {
		t.Fatalf("the demo is not connected but %q", s.ConnStatus.GetUntracked())
	}
	app.Post(s.LeaveDemo)
	app.WaitUntil(5*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "" })
	if hosts, sessions := demoLists(s); hosts != 0 || sessions != 0 || len(s.RemoteSessions.GetUntracked()) != 0 {
		t.Fatalf("the demo left %d computers and %d sessions", hosts, sessions)
	}
	if saved := s.RemoteHostsPref.Get(); saved != "null" {
		t.Fatalf("the demo is still saved: %s", saved)
	}
}

func TestPairingEndsTheDemo(t *testing.T) {
	d, _ := startPairingDaemon(t)
	s, app := startSavedPhone(t, "")
	app.Post(s.StartDemo)
	app.WaitUntil(20*time.Second, func() bool { return len(s.Sessions.GetUntracked()) == 4 })
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator, TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		if err := s.AddHostFromPairing(inv.Link, ""); err != nil {
			t.Error(err)
		}
	})
	app.WaitUntil(20*time.Second, func() bool {
		return !s.InDemo() && s.ConnStatus.GetUntracked() == "connected" && len(s.Sessions.GetUntracked()) == 0
	})
	if hosts, _ := demoLists(s); hosts != 1 || len(s.RemoteSessions.GetUntracked()) != 0 {
		t.Fatalf("%d computers are saved and %d others are shown", hosts, len(s.RemoteSessions.GetUntracked()))
	}
}
