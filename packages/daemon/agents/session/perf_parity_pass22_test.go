//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass22SessionManagerSelectionAndCountsParity(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	fixtures := []protocol.SessionSnapshot{
		{ID: "s-idle-old", WorkspaceID: "ws-1", Provider: "demo", Status: protocol.SessionStatusIdle, UpdatedAt: now.Add(-10 * time.Minute)},
		{ID: "s-idle-new", WorkspaceID: "ws-1", Provider: "demo", Status: protocol.SessionStatusIdle, UpdatedAt: now.Add(-1 * time.Minute)},
		{ID: "s-sub-run", WorkspaceID: "ws-1", ParentSessionID: "s-idle-new", Provider: "demo", Status: protocol.SessionStatusRunning, UpdatedAt: now},
		{ID: "s-arch-run", WorkspaceID: "ws-1", Provider: "demo", Status: protocol.SessionStatusRunning, Archived: true, UpdatedAt: now},
		{ID: "s-ws2-queued", WorkspaceID: "ws-2", Provider: "demo", Status: protocol.SessionStatusIdle, QueuedMessages: []protocol.QueuedMessage{{ID: "q1"}}, UpdatedAt: now},
		{ID: "s-ws3-closed", WorkspaceID: "ws-3", Provider: "demo", Status: protocol.SessionStatusClosed, UpdatedAt: now},
	}
	for _, s := range fixtures {
		if _, err := st.SaveSession(s); err != nil {
			t.Fatal(err)
		}
	}

	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	// Restore in-memory statuses (NewManager settles running -> idle on startup).
	mgr.mu.Lock()
	mgr.sessions["s-sub-run"].snap.Status = protocol.SessionStatusRunning
	mgr.sessions["s-arch-run"].snap.Status = protocol.SessionStatusRunning
	mgr.mu.Unlock()

	var wantActive, wantRunning int
	for _, a := range mgr.List("", false) {
		if !protocol.SessionStateFinished(protocol.SessionHookState(a)) {
			wantActive++
		}
		if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			wantRunning++
		}
	}
	gotActive, gotRunning := mgr.SessionCounts()
	if gotActive != wantActive || gotRunning != wantRunning {
		t.Fatalf("SessionCounts() = (%d, %d), want (%d, %d)", gotActive, gotRunning, wantActive, wantRunning)
	}

	// ws-1: subagent is running (ignored by SelectWorkspaceSession), archived is ignored -> picks s-idle-new.
	sel, ok := mgr.SelectWorkspaceSession("ws-1")
	if !ok || sel.ID != "s-idle-new" {
		t.Fatalf("SelectWorkspaceSession(ws-1) = (%q, %v), want s-idle-new", sel.ID, ok)
	}
	// ws-1: s-sub-run is running -> WorkspaceBusySession finds it.
	busy, ok := mgr.WorkspaceBusySession("ws-1")
	if !ok || busy.ID != "s-sub-run" {
		t.Fatalf("WorkspaceBusySession(ws-1) = (%q, %v), want s-sub-run", busy.ID, ok)
	}
	// ws-2: queued message counts as busy.
	busy2, ok := mgr.WorkspaceBusySession("ws-2")
	if !ok || busy2.ID != "s-ws2-queued" {
		t.Fatalf("WorkspaceBusySession(ws-2) = (%q, %v), want s-ws2-queued", busy2.ID, ok)
	}
	// ws-3: closed -> neither selected nor busy.
	if _, ok := mgr.SelectWorkspaceSession("ws-3"); ok {
		t.Fatal("expected no selected session in ws-3")
	}
	if _, ok := mgr.WorkspaceBusySession("ws-3"); ok {
		t.Fatal("expected no busy session in ws-3")
	}
}
