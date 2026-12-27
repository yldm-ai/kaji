//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/heldfolder"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lastRowOf waits until session id is not at work and returns its last row.
func lastRowOf(t *testing.T, mgr *Manager, id string) protocol.TimelineItem {
	t.Helper()
	waitFor(t, "the end of the turn", func() bool {
		snap, ok := mgr.Get(id)
		return ok && snap.ActiveTurnID == ""
	})
	rows := activeRows(t, mgr, id)
	if len(rows) == 0 {
		t.Fatal("the conversation is empty")
	}
	return rows[len(rows)-1].Item
}

func TestTurnInAFolderThatDoesNotOpen(t *testing.T) {
	patience := folderPatience
	t.Cleanup(func() { folderPatience = patience })
	mgr, prov := newRetryManager(t, 0, retryTry{say: "done"})
	create := func() protocol.SessionSnapshot {
		s, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	held, other := create(), create()
	release := heldfolder.Hold(held.Cwd)
	defer release()

	folderPatience = 100 * time.Millisecond
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: held.ID, Text: "fix it"})
	if last := lastRowOf(t, mgr, held.ID); last.Type != protocol.TimelineError || last.ErrorCode != protocol.ErrorCodeTurnFolderHeld {
		t.Fatalf("the turn in a folder that does not open ends with %s %q %q", last.Type, last.ErrorCode, last.Text)
	}
	if n := len(prov.requests()); n != 0 {
		t.Fatalf("the agent was started %d times in a folder that does not open", n)
	}
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: other.ID, Text: "fix it"})
	if last := lastRowOf(t, mgr, other.ID); last.Type != protocol.TimelineAssistantMessage {
		t.Fatalf("the turn beside it ends with %s %q", last.Type, last.Text)
	}

	// A turn that waits for the folder can be stopped.
	folderPatience = time.Hour
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: held.ID, Text: "again"})
	if err := mgr.Abort(held.ID); err != nil {
		t.Fatal(err)
	}
	if last := lastRowOf(t, mgr, held.ID); last.Type == protocol.TimelineError {
		t.Fatalf("a stopped turn ends with the error %q", last.Text)
	}

	release()
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: held.ID, Text: "once more"})
	if last := lastRowOf(t, mgr, held.ID); last.Type != protocol.TimelineAssistantMessage {
		t.Fatalf("the turn after somebody has answered ends with %s %q", last.Type, last.Text)
	}
}
