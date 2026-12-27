package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The command line creates a session with a key, and its prompt follows in a step of its own. That prompt is the starter's too, whoever asked for the session; the next message is the user's.
func TestAKeyedSessionKeepsItsStarter(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := connectTestClient(t, ctx, d, client.EventHandlers{})
	cfg := protocol.SessionConfig{Provider: "demo"}
	lead, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	starter := func(id string) string {
		t.Helper()
		done, err := cl.WaitForFinish(ctx, id, 10000)
		if err != nil {
			t.Fatal(err)
		}
		return done.Session.Labels["kaji.started-by"]
	}
	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: cfg, CallerSessionID: lead.ID, Prompt: "Summarize the layout", IdempotencyKey: "run-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := starter(child.ID); got != lead.ID {
		t.Fatalf("after its first prompt the session works for %q, want %s", got, lead.ID)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "Now list the tests"}); err != nil {
		t.Fatal(err)
	}
	if got := starter(child.ID); got != "" {
		t.Fatalf("after the user's message it still works for %s", got)
	}

	// With attachments only, the command line sends them once the session is there.
	child, err = cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: cfg, CallerSessionID: lead.ID, IdempotencyKey: "run-2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "Read this", ClientMessageID: "run-2", SentFor: lead.ID}); err != nil {
		t.Fatal(err)
	}
	if got := starter(child.ID); got != lead.ID {
		t.Fatalf("after its attachments the session works for %q, want %s", got, lead.ID)
	}

	// So does the session of a workspace that a session asks for.
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), CallerSessionID: lead.ID, InitialSession: &cfg, InitialPrompt: "Summarize the layout", IdempotencyKey: "ws-1"})
	if err != nil || ws.Session == nil {
		t.Fatalf("workspace: %+v, %v", ws, err)
	}
	if got := starter(ws.Session.ID); got != lead.ID {
		t.Fatalf("the session of the workspace works for %q, want %s", got, lead.ID)
	}
}
