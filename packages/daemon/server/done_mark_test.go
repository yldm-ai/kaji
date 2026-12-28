//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDoneMarkReachesEveryDevice has one client mark a workspace as done, which the daemon saves and tells the others, without a new time of change that would move the workspace in their lists.
func TestDoneMarkReachesEveryDevice(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	updates := make(chan protocol.Workspace, 16)
	dial := func(id string, handlers client.EventHandlers) *client.Client {
		cl := client.New(client.Options{URL: d.WSURL(), ClientID: id}, handlers)
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	phone := dial("phone", client.EventHandlers{OnWorkspaceUpdate: func(ws protocol.Workspace) { updates <- ws }})
	desk := dial("desk", client.EventHandlers{})
	res, err := desk.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Done"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	before, _, err := d.store.GetWorkspace(id)
	if err != nil {
		t.Fatal(err)
	}
	stamp := protocol.DoneStamp(map[string]protocol.DonePosition{"se-1": {Sequence: 4, Status: protocol.SessionStatusIdle}})
	for _, want := range []string{stamp, ""} {
		ws, err := desk.SetWorkspaceDone(ctx, protocol.WorkspaceDoneRequest{WorkspaceID: id, Stamp: want})
		if err != nil || ws.DoneMark != want {
			t.Fatalf("mark %q: %q, %v", want, ws.DoneMark, err)
		}
		for got := false; !got; {
			select {
			case ws := <-updates:
				got = ws.ID == id && ws.DoneMark == want && ws.Sequence > before.Sequence
			case <-ctx.Done():
				t.Fatalf("the other device heard nothing of mark %q", want)
			}
		}
		list, err := phone.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, ws := range list {
			if ws.ID == id && (ws.DoneMark != want || !ws.UpdatedAt.Equal(before.UpdatedAt)) {
				t.Fatalf("the list says %q, changed %s, want %q, %s", ws.DoneMark, ws.UpdatedAt, want, before.UpdatedAt)
			}
		}
	}
	if _, err := desk.SetWorkspaceDone(ctx, protocol.WorkspaceDoneRequest{WorkspaceID: id, Stamp: "yes"}); err == nil {
		t.Fatal("took a mark that no workspace can have")
	}
	if _, err := desk.SetWorkspaceDone(ctx, protocol.WorkspaceDoneRequest{WorkspaceID: "missing", Stamp: stamp}); err == nil {
		t.Fatal("marked a workspace that is not there")
	}
	perms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	if newSessionPermissions(perms).allowsInbound(protocol.MsgWorkspaceDoneSetReq) {
		t.Fatal("a viewer can mark workspaces as done")
	}
}
