//go:build unix && !js

package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every client gets a run with what its steps printed, and the daemon closes a connection that has more to send than protocol.MaxOutboundBufferBytes.
func TestAWorkflowStepThatPrintsMuchKeepsTheConnection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ended, lost := make(chan protocol.WorkflowRun, 8), make(chan error, 8)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnWorkflowUpdate: func(run protocol.WorkflowRun) {
			if run.FinishedAt != nil {
				ended <- run
			}
		},
		OnDisconnect: func(err error) { lost <- err },
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.SubscribeSessionEvents(ctx, []string{protocol.MsgWorkflowUpdateEvent}); err != nil {
		t.Fatal(err)
	}
	wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: "id: noisy\nsteps:\n  - {id: print, kind: shell, command: \"head -c 9000000 /dev/zero | tr '\\\\0' x\"}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RunWorkflow(ctx, wf.ID, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	select {
	case run := <-ended:
		if run.Status != "completed" {
			t.Errorf("the run = %q, %q", run.Status, run.Error)
		}
	case err := <-lost:
		t.Fatalf("the connection was closed: %v", err)
	case <-ctx.Done():
		t.Fatal("the client did not hear of the end of the run")
	}

	if runs, err := cl.ListWorkflowRuns(ctx, wf.ID, 5); err != nil || len(runs) != 1 {
		t.Errorf("runs = %d, %v", len(runs), err)
	}
}
