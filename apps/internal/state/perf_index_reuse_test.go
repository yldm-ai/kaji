package state

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A list that is gone gives its memory to the next one of its size. An index that knew it by that address alone took the next list for the same and did not find what is in it, so an update of a session added it a second time.
func TestAnIndexTellsANewListFromAFreedOne(t *testing.T) {
	var sessions, workspaces idIndex
	for i := range 300 {
		id := fmt.Sprintf("s%d", i)
		if got := sessions.findSession([]protocol.SessionSnapshot{{ID: id}}, id); got != 0 {
			t.Fatalf("session %s of list %d is at %d, want 0", id, i, got)
		}
		if got := workspaces.findWorkspace([]protocol.Workspace{{ID: id}}, id); got != 0 {
			t.Fatalf("workspace %s of list %d is at %d, want 0", id, i, got)
		}
		runtime.GC()
	}
}

func TestSelectedSessionAndWorkspaceMemoIsolation(t *testing.T) {
	root := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(root.Dispose)

	app := NewAppState(root, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.Workspaces.Set([]protocol.Workspace{
		{ID: "ws-1", Title: "One", Cwd: "/one"},
		{ID: "ws-2", Title: "Two", Cwd: "/two"},
	})
	app.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "s-1", WorkspaceID: "ws-1", Title: "S1", Status: protocol.SessionStatusIdle},
		{ID: "s-2", WorkspaceID: "ws-2", Title: "S2", Status: protocol.SessionStatusIdle},
		{ID: "s-3", WorkspaceID: "ws-1", Title: "S3", Status: protocol.SessionStatusRunning},
	})
	app.SelectedWorkspaceID.Set("ws-1")
	app.SelectedSessionID.Set("s-1")

	var wsRuns, sesRuns int
	root.Effect(func() {
		_ = app.SelectedWorkspace()
		wsRuns++
	})
	root.Effect(func() {
		_ = app.SelectedSession()
		sesRuns++
	})
	if wsRuns != 1 || sesRuns != 1 {
		t.Fatalf("initial runs = (%d, %d), want (1, 1)", wsRuns, sesRuns)
	}

	// Updating an unrelated session in-place via upsertSession must not notify SelectedSession or SelectedWorkspace observers.
	app.upsertSession(protocol.SessionSnapshot{
		ID:          "s-2",
		WorkspaceID: "ws-2",
		Title:       "S2 updated",
		Status:      protocol.SessionStatusRunning,
	})
	if wsRuns != 1 || sesRuns != 1 {
		t.Fatalf("unrelated upsert woke observers: (%d, %d), want (1, 1)", wsRuns, sesRuns)
	}

	// Updating the selected session in-place via upsertSession MUST notify SelectedSession observers.
	app.upsertSession(protocol.SessionSnapshot{
		ID:          "s-1",
		WorkspaceID: "ws-1",
		Title:       "S1 updated",
		Status:      protocol.SessionStatusRunning,
	})
	if sesRuns != 2 {
		t.Fatalf("selected session upsert runs = %d, want 2", sesRuns)
	}
	if got := app.SelectedSession(); got == nil || got.Title != "S1 updated" || got.Status != protocol.SessionStatusRunning {
		t.Fatalf("SelectedSession() = %+v, want updated S1", got)
	}

	// Verify ForEachWorkspaceSession visits only workspace ws-1's sessions in order.
	var gotIDs []string
	app.ForEachWorkspaceSession("ws-1", func(a *protocol.SessionSnapshot) {
		gotIDs = append(gotIDs, a.ID)
	})
	if len(gotIDs) != 2 || gotIDs[0] != "s-1" || gotIDs[1] != "s-3" {
		t.Fatalf("ForEachWorkspaceSession(ws-1) = %v, want [s-1 s-3]", gotIDs)
	}
}

// What a caller got stays what it was: a git command that runs in the background reads the folder after the user went on to other workspaces.
func TestTheSelectionACallerHoldsDoesNotChange(t *testing.T) {
	root := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(root.Dispose)

	app := NewAppState(root, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	var workspaces []protocol.Workspace
	var sessions []protocol.SessionSnapshot
	for i := range 4 {
		workspaces = append(workspaces, protocol.Workspace{ID: fmt.Sprintf("ws-%d", i), Cwd: fmt.Sprintf("/%d", i)})
		sessions = append(sessions, protocol.SessionSnapshot{ID: fmt.Sprintf("s-%d", i), WorkspaceID: workspaces[i].ID})
	}
	app.Workspaces.Set(workspaces)
	app.Sessions.Set(sessions)
	var heldWorkspaces []*protocol.Workspace
	var heldSessions []*protocol.SessionSnapshot
	for i := range workspaces {
		app.SelectedWorkspaceID.Set(workspaces[i].ID)
		app.SelectedSessionID.Set(sessions[i].ID)
		heldWorkspaces = append(heldWorkspaces, app.SelectedWorkspace())
		heldSessions = append(heldSessions, app.SelectedSession())
	}
	for i := range workspaces {
		if got := heldWorkspaces[i]; got.ID != workspaces[i].ID || got.Cwd != workspaces[i].Cwd {
			t.Errorf("the workspace taken as %s is now %s in %s", workspaces[i].ID, got.ID, got.Cwd)
		}
		if got := heldSessions[i].ID; got != sessions[i].ID {
			t.Errorf("the session taken as %s is now %s", sessions[i].ID, got)
		}
	}
}
