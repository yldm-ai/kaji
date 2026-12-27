//go:build !js

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MissingGit covers a computer without git: the Git pane and Home name what is missing and lead to its installation, and both work as soon as the user comes back to the window with git installed.
func MissingGit(t *testing.T) {
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "no-git-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "shop")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, dir, "add", "-A")
	fixture.RunGitT(t, dir, "commit", "-m", "initial")

	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	d := fixture.StartTestDaemon(t)
	t.Setenv("PATH", t.TempDir())
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: "shop"}); err != nil || p.IsGitRepo {
		t.Fatalf("project %+v, %v", p, err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Checkout", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Summarize the files"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. The Git pane says what is missing and leads to it.
	row := "id:ws-row-" + ws.Workspace.ID
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press(row)
	fixture.ShowDocument(app, "git")
	if v := app.WaitFor("id:pane-git >> id:git-missing", 10*time.Second); v.Text != "Git is not installed on this computer." {
		t.Fatalf("the Git pane says %q", v.Text)
	}
	app.Settle()
	if app.Exists("id:ship-action") {
		t.Error("the header offers a delivery step without a repository")
	}
	app.Screenshot("missing-git/pane")
	app.Press("id:pane-git >> id:git-install")
	if !slices.Contains(app.OpenedURLs, state.GitGuide) {
		t.Fatalf("the button opened %q", app.OpenedURLs)
	}

	// 2. Home says it where the task would get its worktree.
	app.Key("mod+8")
	app.WaitFor("id:home-dispatch-input", 10*time.Second)
	app.WaitFor("id:home-git-missing", 10*time.Second)
	if app.Exists("id:home-worktree") {
		t.Error("Home offers a worktree without git")
	}
	app.Settle()
	app.Screenshot("missing-git/home")

	// 3. The user installs git in another window and comes back.
	t.Setenv("PATH", path)
	back := func() {
		if !fixture.Headless() {
			// A real window reports its own focus. Kaji looks again when Home and the workspace are opened, too.
			return
		}
		env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Lifecycle: core.LifecycleInactive}
		app.SetEnvironment(env)
		env.Lifecycle = core.LifecycleActive
		app.SetEnvironment(env)
	}
	back()
	if !fixture.Headless() {
		app.Press(row)
		app.WaitForGone("id:home-dispatch-input", 5*time.Second)
		app.Key("mod+8")
	}
	app.WaitFor("id:home-worktree", 10*time.Second)
	app.WaitForGone("id:home-git-missing", 3*time.Second)
	if list, err := cl.ListProjects(ctx); err != nil || len(list) != 1 || !list[0].IsGitRepo {
		t.Fatalf("projects %+v, %v", list, err)
	}
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press(row)
	fixture.ShowDocument(app, "git")
	back()
	app.WaitFor("id:pane-git >> id:git-branch-select", 10*time.Second)
	app.WaitFor("id:ship-primary", 10*time.Second)

	// 4. A folder without a repository says so and offers no delivery step.
	notes := filepath.Join(root, "notes")
	if err := os.Mkdir(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: notes, Name: "notes"}); err != nil {
		t.Fatal(err)
	}
	plain, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: notes, Title: "Notes", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Summarize the files"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.RevealRow(app, plain.Workspace.ID)
	app.Press("id:ws-row-" + plain.Workspace.ID)
	if v := app.WaitFor("id:ship-reason", 10*time.Second); v.Text != "Not a git repository" {
		t.Errorf("the header of a plain folder says %q", v.Text)
	}
	app.WaitForGone("id:ship-primary", 3*time.Second)
}
