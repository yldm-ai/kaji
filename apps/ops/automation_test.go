//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
	"time"
)

func TestFocusedAutomation(t *testing.T) {
	runApproval(t, focused.Start(t, shell.Client, "automation", false), "Review the build notes", "")
}

func TestLiveProjectWorkflow(t *testing.T) {
	a := focused.Live(t, shell.Client, "automation")
	prompt, value := a.FileChallenge(t)
	runApproval(t, a, prompt, value)
}

func runApproval(t *testing.T, a *focused.Team, prompt, expected string) {
	t.Helper()
	const wait = 15 * time.Second
	a.WaitFor("id:step-1-text", wait)
	a.Type("id:automation-name", "Delivery check")
	a.Type("id:step-1-text", prompt)
	a.Press("id:automation-gate")
	a.WaitFor("id:step-2-text", wait)
	a.Type("id:step-2-text", "Ready for review?")
	a.Press("id:step-2-up")
	a.Press("id:step-2-down")
	a.Press("id:focus-settings")
	a.WaitForGone("id:automation-name", wait)
	a.Press("id:btn-settings-back")
	a.WaitFor("id:automation-name", wait)
	if a.Find("id:automation-name").Text != "Delivery check" || !a.Exists("id:step-2-text") || a.Find("id:step-1-text").Text != prompt || a.Find("id:step-2-text").Text != "Ready for review?" {
		t.Fatal("lost workflow draft on return from settings")
	}
	a.WaitUntil(wait, func() bool { return a.Enabled("id:automation-save") })
	if expected == "" {
		a.Screenshot("automation")
	}
	a.Press("id:automation-save")
	a.WaitFor("id:automations-surface", wait)
	list, err := a.Client.ListWorkflows(t.Context())
	if err != nil || len(list) != 1 || len(list[0].Steps) != 2 || list[0].Steps[0].Kind != "bot" || list[0].Steps[0].BotID != protocol.PrimaryBotTarget || list[0].Steps[1].Kind != "gate" {
		t.Fatalf("workflow: %+v %v", list, err)
	}
	ctx := t.Context()
	run := "id:wf-run-" + list[0].ID
	a.WaitFor(run, wait)
	a.Press(run)
	if expected != "" {
		a.WaitForReply(t, expected)
	}
	a.WaitUntil(wait, func() bool {
		runs, err := a.Client.ListWorkflowRuns(ctx, list[0].ID, 1)
		if err != nil || len(runs) != 1 || runs[0].PendingGate == nil {
			return false
		}
		session, err := a.Client.GetSession(ctx, runs[0].Steps[0].SessionID)
		return err == nil && session.Labels["kaji.bot_id"] == a.Bot.ID
	})
	a.WaitFor("id:wf-gate-choice-approve", wait)
	a.Press("id:wf-gate-choice-approve")
	a.WaitUntil(wait, func() bool {
		runs, err := a.Client.ListWorkflowRuns(ctx, list[0].ID, 1)
		return err == nil && len(runs) == 1 && runs[0].Status == "completed" && runs[0].PendingGate == nil
	})
	// The page says it in the words of the user, not in those of the protocol.
	a.WaitFor("text:Completed", wait)
	a.WaitFor("text:Manual", wait)
	a.Press("id:automations-tab-schedules")
	a.WaitFor("id:automations-tab-workflows", wait)
	a.Press("id:focus-settings")
	a.WaitForGone("id:automation-build", wait)
	a.Press("id:btn-settings-back")
	a.WaitFor("id:screen-schedules", wait)
	a.Press("id:automation-build")
	a.WaitFor("id:automation-name", wait)
	if a.Find("id:automation-name").Text != "" || a.Exists("id:step-2-text") {
		t.Fatal("saved workflow was restored as an unsent draft")
	}
}

func TestAutomationKeepsChosenWorkspace(t *testing.T) {
	a := focused.Start(t, shell.Client, "automation", false)
	const wait = 15 * time.Second
	a.WaitFor("id:automation-name", wait)
	a.Type("id:automation-name", "Release workflow")
	a.Type("id:step-1-text", "Summarize changes")
	a.WaitUntil(wait, func() bool { return a.Enabled("id:automation-save") })
	repo := t.TempDir()
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "commit", "--allow-empty", "-m", "Initial")
	project, err := a.Client.CreateProject(t.Context(), protocol.CreateProjectRequest{Name: "Reports", Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Client.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{ProjectID: project.ID, Cwd: repo, Title: "Second checkout"})
	if err != nil {
		t.Fatal(err)
	}
	a.Press("id:automation-workspace")
	a.WaitFor("text:/Second checkout/", wait)
	a.Key("escape")
	a.WaitForGone("text:/Second checkout/", wait)
	a.Settle()
	a.Screenshot("automation/target")
	if !a.Enabled("id:automation-save") {
		t.Fatal("adding another workspace unbound the draft from the first")
	}
	a.Press("id:automation-save")
	a.WaitFor("id:automations-surface", wait)
	list, err := a.Client.ListWorkflows(t.Context())
	if err != nil || len(list) != 1 || len(list[0].Steps) != 1 || list[0].Steps[0].WorkspaceID != a.Workspace.ID {
		t.Fatalf("workflow changed its destination: %+v, %v", list, err)
	}
}

func TestAutomationRestoresSteps(t *testing.T) {
	const wait = 10 * time.Second
	a := focused.Start(t, shell.Client, "automation", false)
	a.WaitFor("id:step-1-text", wait)
	a.Type("id:automation-name", "Build checks")
	a.Type("id:step-1-text", "Inspect")
	a.Press("id:automation-gate")
	a.Type("id:step-2-text", "Approve?")
	a.Press("id:step-1-duplicate")
	if a.Find("id:step-3-text").Text != "Inspect" || !a.Exists("id:step-3-bot") {
		t.Fatal("duplicating a bot step lost its target or prompt")
	}
	a.Type("id:step-3-text", " again")
	a.Press("id:step-2-duplicate")
	if a.Find("id:step-4-text").Text != "Approve?" || a.Exists("id:step-4-bot") {
		t.Fatal("duplicating an approval changed the step kind")
	}
	a.Press("id:step-4-remove")
	a.Press("id:step-3-remove")
	a.Type("id:step-1-text", " files")
	a.Press("id:automation-undo-remove")
	if a.Find("id:step-1-text").Text != "Inspect files" || a.Find("id:step-3-text").Text != "Inspect again" {
		t.Fatal("undo restored an older draft over an edit")
	}
	a.Press("id:automation-undo-remove")
	if a.Enabled("id:automation-undo-remove") {
		t.Fatal("undo remained available with no steps left to restore")
	}
	a.WaitUntil(wait, func() bool { return a.Enabled("id:automation-save") })
	a.Press("id:automation-save")
	a.WaitFor("id:automations-surface", wait)
	list, err := a.Client.ListWorkflows(t.Context())
	if err != nil || len(list) != 1 || len(list[0].Steps) != 4 {
		t.Fatalf("saved workflows = %d, error = %v", len(list), err)
	}
	s := list[0].Steps
	if s[0].Prompt != "Inspect files" || s[1].Prompt != "Inspect again" || s[2].Prompt != "Approve?\n\n{{steps.step_2.output}}" || s[3].Prompt != "Approve?\n\n{{steps.step_3.output}}" {
		t.Fatalf("wrong order or references after restore: %+v", s)
	}
}
