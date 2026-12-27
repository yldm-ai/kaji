//go:build !js

package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnEndedDemoSwarmStaysEnded ends a painting swarm after a part is done. The message about it names the swarm and what was painted, which the demo lead must not take for the wish to paint with a new one.
func TestAnEndedDemoSwarmStaysEnded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := startSwarmDaemon(t, t.TempDir())
	liftLoadCap(t, d)
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.SwarmMaxWorkers = 1 }); err != nil {
		t.Fatal(err)
	}
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: home, Title: "Studio"})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: home, Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "Paint a small sunset with a swarm"}); err != nil {
		t.Fatal(err)
	}
	var id string
	waitFor(t, 60*time.Second, "a painted part", func() bool {
		swarms := d.sessions.SwarmStatus()
		if len(swarms) != 1 {
			return false
		}
		id = swarms[0].ID
		return slices.ContainsFunc(swarms[0].Tasks, func(task protocol.SwarmTaskState) bool { return task.State == protocol.SwarmStateDone })
	})
	if err := cl.EndSwarm(ctx, id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the message", func() bool { return len(leadHeard(t, d, lead.ID)) > 0 })
	if heard := leadHeard(t, d, lead.ID)[0]; !strings.Contains(heard, "The user ended the swarm.") || !strings.Contains(heard, "Painted ") {
		t.Fatalf("heard %q", heard)
	}
	waitFor(t, 30*time.Second, "the answer to it", func() bool {
		snap, _ := d.sessions.Get(lead.ID)
		return snap.ActiveTurnID == "" && len(snap.QueuedMessages) == 0
	})
	if swarms := d.sessions.SwarmStatus(); len(swarms) != 0 {
		t.Fatalf("the lead started swarm %s with %d tasks after the end of %s", swarms[0].ID, len(swarms[0].Tasks), id)
	}
}
