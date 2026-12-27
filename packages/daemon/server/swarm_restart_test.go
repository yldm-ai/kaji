//go:build !js

package server

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRestartKeepsTheTimeOfASwarm closes a daemon long before the minute after which a swarm at work saves its time.
func TestRestartKeepsTheTimeOfASwarm(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	d := startTestDaemon(t, home)
	lead, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	// A worker on a host that is not linked counts as working.
	if err := st.SaveSwarm(store.Swarm{ID: "fg-restart", CallerSessionID: lead.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFinishSubscription(store.FinishSubscription{ID: "sub-1", CallerSessionID: lead.ID, ChildSessionID: "se-far@kaji-far", GroupID: "fg-restart", CreatedAt: time.Now().UTC(), Task: &store.SwarmTask{Title: "Far"}, Remote: &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	d = startTestDaemon(t, home)
	var before float64
	// The budget is looked at every 5 seconds.
	waitFor(t, 20*time.Second, "some work", func() bool { before = d.sessions.SwarmBudget("fg-restart").Minutes; return before > 0 })
	d.Close()
	d = startTestDaemon(t, home)
	if after := d.sessions.SwarmBudget("fg-restart").Minutes; after < before {
		t.Fatalf("%.3f minutes before the restart, %.3f after", before, after)
	}
}
