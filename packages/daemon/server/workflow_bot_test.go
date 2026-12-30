//go:build !js

package server

import (
	"context"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
	"time"
)

func TestTeamWorkflowBot(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "workflow-team"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	p := boardTestRepo(t, ctx, cl)
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: p.ID, Cwd: p.Path})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Atlas", Provider: "demo", Model: "kaji-careful"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Orbit", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	group, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{Name: "Atlas team", ProjectID: &p.ID, MemberBotIDs: []string{bot.ID}})
	if err != nil {
		t.Fatal(err)
	}
	wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{Name: "Team", Cwd: ws.Workspace.Cwd, Steps: []protocol.WorkflowStep{{ID: "read", Kind: "bot", WorkspaceID: ws.Workspace.ID, BotID: bot.ID, Prompt: "Read the guide", Provider: "invalid", Mode: "full"}}})
	if err != nil {
		t.Fatal(err)
	}
	run := func() protocol.WorkflowRun {
		started, err := cl.RunWorkflow(ctx, wf.ID, ws.Workspace.Cwd, nil)
		if err != nil {
			t.Fatal(err)
		}
		for ctx.Err() == nil {
			runs, err := cl.ListWorkflowRuns(ctx, wf.ID, 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range runs {
				if r.ID == started.ID && r.FinishedAt != nil {
					return r
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(ctx.Err())
		return protocol.WorkflowRun{}
	}
	r := run()
	if r.Status != "completed" || len(r.Steps) != 1 {
		t.Fatalf("run: %+v", r)
	}
	s, err := cl.GetSession(ctx, r.Steps[0].SessionID)
	if err != nil || s.WorkspaceID != ws.Workspace.ID || s.Labels["kaji.bot_id"] != bot.ID || s.Provider != "demo" || s.Mode == "full" {
		t.Fatalf("unexpected session: %s %v", s.ID, err)
	}
	group.MemberBotIDs = []string{other.ID}
	group.LeadBotID = other.ID
	if _, err = cl.UpsertBotGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	if r := run(); r.Status != "failed" || len(r.Steps) != 1 || r.Steps[0].SessionID != "" {
		t.Fatalf("removed member started a session: %+v", r)
	}
}
