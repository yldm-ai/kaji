//go:build !js

package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProjectAgent gives one project an agent of its own: it is chosen on the project's page, Home and new sessions of the project start with it, and the other project keeps what was used last.
func ProjectAgent(t *testing.T) {
	// Keep the host's own provider settings out of the test, and give it a second provider.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	fixture.InstallFakeCodex(t)
	app, cl, session := fixture.StartApprovalsTestApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base, err := os.MkdirTemp("/tmp", "acme-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	shop := filepath.Join(base, "storefront")
	if err := os.Mkdir(shop, 0o755); err != nil {
		t.Fatal(err)
	}
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: shop, Name: "storefront"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: shop, Title: "storefront"})
	if err != nil {
		t.Fatal(err)
	}
	demo, err := cl.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := ""
	for _, p := range demo {
		if p.ID != proj.ID {
			other = p.ID
		}
	}

	// 1. The project's page offers the agents with their models.
	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	row := "id:projects-row-" + proj.ID
	app.WaitUntil(5*time.Second, func() bool { return app.Exists(row) || app.Exists("id:archive-return") })
	if !app.Exists(row) {
		// The page of the project on screen is open.
		app.Press("id:archive-return")
		app.WaitFor(row, 3*time.Second)
	}
	app.Press(row)
	app.WaitFor("id:projects-agent >> text:Same as last time", 5*time.Second)
	app.Press("id:projects-agent")
	option := "role:option /Codex · GPT-6-Luna/"
	app.WaitFor(option, 5*time.Second)
	app.Press(option)
	app.WaitFor("id:projects-agent >> text:/GPT-6-Luna/", 3*time.Second)
	app.Settle()
	app.Screenshot("project-agent/project")
	app.Press("id:projects-save")
	app.WaitUntil(5*time.Second, func() bool {
		list, err := cl.ListProjects(ctx)
		if err != nil {
			return false
		}
		for _, p := range list {
			if p.ID == proj.ID {
				return p.Agent == (protocol.ProjectAgent{Provider: "codex", Model: "gpt-6-luna"})
			}
		}
		return false
	})

	// 2. Home follows the project.
	app.Press("id:nav-home")
	app.WaitFor("id:home-project", 5*time.Second)
	pick := func(id string) {
		app.Press("id:home-project")
		app.WaitFor("id:home-project-"+id, 5*time.Second)
		app.Press("id:home-project-" + id)
		app.WaitForGone("id:home-project-search", 3*time.Second)
	}
	pick(other)
	app.WaitForGone("id:home-config-face >> text:/GPT-6-Luna/", 3*time.Second)
	pick(proj.ID)
	app.WaitFor("id:home-config-face >> text:/GPT-6-Luna/", 3*time.Second)
	app.Settle()
	app.Screenshot("project-agent/home")
	// What is picked by hand belongs to that project's next task.
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.WaitFor("id:home-config-face >> text:/Kaji Demo Agent/", 3*time.Second)
	pick(other)
	pick(proj.ID)
	app.WaitFor("id:home-config-face >> text:/GPT-6-Luna/", 3*time.Second)

	// 3. So does a workspace of the project without a session, while the session of the other one keeps its agent.
	app.Press("id:ws-row-" + ws.Workspace.ID)
	fixture.WaitForConfig(app, "^Kaji · Codex · GPT-6-Luna", 5*time.Second)
	app.Press("id:ws-row-" + session.WorkspaceID)
	fixture.WaitForConfig(app, "Kaji Demo Agent", 5*time.Second)
}
