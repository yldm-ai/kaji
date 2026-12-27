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
	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: cfg, CallerSessionID: lead.ID, Prompt: "Summarize the layout", IdempotencyKey: "run-1"})
	if err != nil {
		t.Fatal(err)
	}
	starter := func() string {
		t.Helper()
		done, err := cl.WaitForFinish(ctx, child.ID, 10000)
		if err != nil {
			t.Fatal(err)
		}
		return done.Session.Labels["kaji.started-by"]
	}
	if got := starter(); got != lead.ID {
		t.Fatalf("after its first prompt the session works for %q, want %s", got, lead.ID)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "Now list the tests"}); err != nil {
		t.Fatal(err)
	}
	if got := starter(); got != "" {
		t.Fatalf("after the user's message it still works for %s", got)
	}
}
