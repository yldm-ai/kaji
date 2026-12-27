//go:build unix && !ios && !android

package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A workflow has no session of a workspace, so the clients are told when one of its runs waits for an approval or fails: of several failures once, until the user has seen them.
func TestWorkflowTellsTheClients(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	told := make(chan protocol.AutomationAttentionEvent, 8)
	ended := make(chan protocol.WorkflowRun, 64)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnAutomationAttention: func(ev protocol.AutomationAttentionEvent) { told <- ev },
		OnWorkflowUpdate: func(run protocol.WorkflowRun) {
			if run.FinishedAt != nil {
				ended <- run
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.SubscribeSessionEvents(ctx, []string{protocol.MsgWorkflowUpdateEvent}); err != nil {
		t.Fatal(err)
	}
	wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: "id: release\nname: Release\nsteps:\n  - id: ask\n    kind: gate\n    prompt: Ship it?\n  - id: work\n    kind: shell\n    command: exit 3\n"})
	if err != nil {
		t.Fatal(err)
	}
	next := func(what string) protocol.AutomationAttentionEvent {
		t.Helper()
		select {
		case ev := <-told:
			return ev
		case <-ctx.Done():
			t.Fatalf("no word of %s", what)
			return protocol.AutomationAttentionEvent{}
		}
	}
	dir := t.TempDir()
	run := func() {
		t.Helper()
		r, err := cl.RunWorkflow(ctx, wf.ID, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ev := next("the approval"); ev.Kind != protocol.AutomationWorkflow || ev.ID != wf.ID || ev.RunID != r.ID || ev.Reason != protocol.AttentionPermission || ev.Body != "Ship it?" {
			t.Fatalf("the approval = %+v", ev)
		}
		if err := cl.ResolveWorkflowGate(ctx, r.ID, "Approve"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ended:
		case <-ctx.Done():
			t.Fatal("the run did not end")
		}
	}
	run()
	if ev := next("the failure"); ev.Reason != protocol.AttentionError || ev.Name != "Release" || ev.Body == "" {
		t.Fatalf("the failure = %+v", ev)
	}
	run()
	time.Sleep(100 * time.Millisecond)
	if len(told) != 0 {
		t.Fatalf("the second failure is told as well: %+v", <-told)
	}
	if alerts, err := cl.ListAutomationAlerts(ctx); err != nil || len(alerts) != 1 || alerts[0].ID != wf.ID || alerts[0].Reason != protocol.AttentionError || alerts[0].Text == "" {
		t.Fatalf("the alerts = %+v, %v", alerts, err)
	}
	if err := cl.MarkAutomationSeen(ctx, protocol.AutomationSeenRequest{WorkflowID: wf.ID}); err != nil {
		t.Fatal(err)
	}
	if alerts, err := cl.ListAutomationAlerts(ctx); err != nil || len(alerts) != 0 {
		t.Fatalf("the alerts after a look = %+v, %v", alerts, err)
	}
	runs, err := cl.ListWorkflowRuns(ctx, wf.ID, 10)
	if err != nil || len(runs) != 2 || runs[0].Unseen || runs[1].Unseen {
		t.Fatalf("after a look: %+v, %v", runs, err)
	}
	if err := cl.MarkAutomationSeen(ctx, protocol.AutomationSeenRequest{}); err == nil {
		t.Fatal("a look at nothing was taken")
	}
}
