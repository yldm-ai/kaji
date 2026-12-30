//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/automation/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedAutomation(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
	const wait = 15 * time.Second
	a.WaitFor("id:step-1-text", wait)
	a.Type("id:automation-name", "Delivery check")
	a.Type("id:step-1-text", "Review the build notes")
	a.Press("id:automation-gate")
	a.WaitFor("id:step-2-text", wait)
	a.Type("id:step-2-text", "Ready for review?")
	a.Press("id:step-2-up")
	a.Press("id:step-2-down")
	a.WaitUntil(wait, func() bool { return a.Enabled("id:automation-save") })
	a.Screenshot("automation")
	a.Press("id:automation-save")
	a.WaitFor("id:automations-surface", wait)
	list, err := a.Client.ListWorkflows(t.Context())
	if err != nil || len(list) != 1 || len(list[0].Steps) != 2 || list[0].Steps[0].Kind != "bot" || list[0].Steps[0].BotID != protocol.PrimaryBotTarget || list[0].Steps[1].Kind != "gate" {
		t.Fatalf("workflow: %+v %v", list, err)
	}
	ctx := t.Context()
	run, err := a.Client.RunWorkflow(ctx, list[0].ID, a.Workspace.Cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.WaitUntil(wait, func() bool {
		runs, err := a.Client.ListWorkflowRuns(ctx, list[0].ID, 1)
		if err != nil || len(runs) != 1 || runs[0].PendingGate == nil {
			return false
		}
		session, err := a.Client.GetSession(ctx, runs[0].Steps[0].SessionID)
		return err == nil && session.Labels["kaji.bot_id"] == a.Bot.ID
	})
	if err := a.Client.ResolveWorkflowGate(ctx, run.ID, "Approve"); err != nil {
		t.Fatal(err)
	}
	a.Press("id:automations-tab-schedules")
	a.WaitFor("id:automations-tab-workflows", wait)
}
