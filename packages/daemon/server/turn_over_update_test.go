//go:build unix && !js

package server

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheEndOfATurnFromBeforeAnUpdateIsNoticed: a session is at work when the daemon starts, because its turn went on in its worker, and nothing but the end of the turn changes the session.
func TestTheEndOfATurnFromBeforeAnUpdateIsNoticed(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	wf, err := d.workflows.Save(protocol.WorkflowSpec{YAMLSource: "id: on-finish\ntrigger: hook:session.finished\nsteps:\n  - command: echo done\n"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialPrompt: "Hang forever", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	id := resp.Session.ID
	waitFor(t, 20*time.Second, "the turn to run", func() bool {
		s, _ := d.sessions.Get(id)
		return s.Status == protocol.SessionStatusRunning && s.Activity != ""
	})
	if _, err := d.changeWorkspace(resp.Workspace.ID, func(ws *protocol.Workspace) { ws.ArenaCheck = &protocol.ArenaCheck{Command: "true"} }); err != nil {
		t.Fatal(err)
	}

	// What the next daemon does while it starts.
	d.arenaChecks.close()
	d.unsubHook()
	d.wireWorkflowHooks()
	d.arenaChecks = startArenaChecks(d)

	if err := d.sessions.Abort(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the check of the arena entry", func() bool {
		ws, _, err := d.store.GetWorkspace(resp.Workspace.ID)
		return err == nil && ws.ArenaCheck.Status == protocol.ArenaCheckPassed
	})
	waitFor(t, 20*time.Second, "the workflow that runs when a session finishes", func() bool {
		runs, err := d.workflows.ListRuns(wf.ID, 10)
		return err == nil && len(runs) == 1
	})
}
