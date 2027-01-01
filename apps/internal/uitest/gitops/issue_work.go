//go:build !js

package gitops

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// IssueWork covers an issue that a workspace works on already: the issue list on the desktop and on a phone says so and opens that workspace, and starting work there is called another one.
func IssueWork(t *testing.T) {
	fixture.UseDemoGitLabForge(t)
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	workspaces, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(workspaces) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	ws := workspaces[0]
	app.Press("id:ws-header-more")
	app.Press("id:ws-more-tasks")
	app.Press("id:ws-more-tasks-github")
	app.WaitFor("id:btn-issue-start-#4 >> text:Start Worktree", 10*time.Second)
	if app.Exists("id:btn-issue-open-#4") {
		t.Fatal("an issue nobody works on is shown as in progress")
	}

	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo"}, Issue: &protocol.ForgeIssue{Provider: "gitlab", Number: 4, Title: "Engine overheats on ascent", State: "open", URL: "https://gitlab.com/acme/rocket/-/issues/4"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:btn-issue-open-#4", 10*time.Second)
	app.WaitFor("id:btn-issue-start-#4 >> text:Start Another", 3*time.Second)
	if app.Exists("id:btn-issue-open-#6") {
		t.Error("another issue is shown as in progress too")
	}
	app.Settle()
	app.Screenshot("issue-work/issues")
	app.Press("id:btn-issue-open-#4")
	app.Settle()

	phone := fixture.StartPhoneTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, ws.ID)
	phone.Press("id:ws-row-" + ws.ID)
	phone.WaitFor("id:mobile-workspace-header", 5*time.Second)
	phone.Press("id:thread-contact")
	phone.WaitFor("id:phone-contact", 3*time.Second)
	phone.ScrollIntoView("id:contact-pane-git")
	phone.Press("id:contact-pane-git")
	phone.WaitFor("id:phone-pane-git", 3*time.Second)
	phone.Press("id:git-more")
	phone.WaitFor("id:ws-more-tasks-github", 3*time.Second)
	phone.ScrollIntoView("id:ws-more-tasks-github")
	phone.Press("id:ws-more-tasks-github")
	phone.WaitFor("id:btn-issue-open-#4", 10*time.Second)
	phone.WaitFor("text:#4 · In Progress", 3*time.Second)
	phone.Settle()
	phone.Screenshot("issue-work/phone")

	// Once the work is put away, the issue is free again.
	if _, err := cl.ArchiveWorkspace(ctx, made.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}
	phone.WaitForGone("id:btn-issue-open-#4", 10*time.Second)
}
