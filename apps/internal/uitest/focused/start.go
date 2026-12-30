//go:build !js

// Package focused exercises desktop clients with a local team and repository.
package focused

import (
	"crypto/rand"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type Team struct {
	*nsgotest.App
	Client        *client.Client
	Bot           protocol.Bot
	Group         protocol.BotGroup
	Workspace     protocol.Workspace
	First, Second protocol.SessionSnapshot
}

func Start(t *testing.T, client desktop.Client, tool string, ask bool) *Team {
	t.Helper()
	return start(t, client, tool, ask, false, nil)
}

// Live uses an explicitly selected local Codex account. Never fall back to the offline provider.
func Live(t *testing.T, client desktop.Client, tool string) *Team {
	t.Helper()
	fixture.LiveCodex(t)
	return start(t, client, tool, false, true, nil)
}

// Restore starts from stored work without dispatching unrelated tasks.
func Restore(t *testing.T, client desktop.Client, tool string, storage map[string]string) *Team {
	t.Helper()
	return start(t, client, tool, false, false, storage)
}

func start(t *testing.T, client desktop.Client, tool string, ask, live bool, storage map[string]string) *Team {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("auto_approve: off\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx := t.Context()
	repo := filepath.Join(t.TempDir(), "payments")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	readme := filepath.Join(repo, "README.md")
	if err := os.WriteFile(readme, []byte("# Payments\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "Initial")
	p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Name: "payments", Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	provider, firstModel, secondModel := "demo", "kaji-careful", "kaji-fast"
	if live {
		provider, firstModel, secondModel = "codex", "", ""
	}
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Atlas", Provider: provider, Model: firstModel})
	if err != nil {
		t.Fatal(err)
	}
	other, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Nova", Provider: provider, Model: secondModel})
	if err != nil {
		t.Fatal(err)
	}
	group, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{Name: "Payments", Description: "Release planning", ProjectID: &p.ID, MemberBotIDs: []string{bot.ID, other.ID}, LeadBotID: bot.ID})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: p.ID, Cwd: repo, Title: "Payments service"})
	if err != nil {
		t.Fatal(err)
	}
	makeSession := func(title, prompt string) protocol.SessionSnapshot {
		s, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: repo, Config: protocol.SessionConfig{Title: title, Provider: "demo", Model: "kaji-fast"}, Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var first, second protocol.SessionSnapshot
	if !live && storage == nil {
		first = makeSession("Review the API", "Summarize the payments API for the release team. Check that retries preserve the original payment ID and never charge a customer twice.")
		prompt := "Plan integration coverage for checkout and refunds. Include failed payments, duplicate callbacks and a timeout while confirming an order."
		if ask {
			prompt = "Run shell verification with permission"
		}
		second = makeSession("Release checks", prompt)
	}
	if _, err := cl.UpdateSessionPreferences(ctx, protocol.SessionPreferenceChange{Provider: provider}); err != nil {
		t.Fatal(err)
	}
	view := func(cx *core.Scope) core.Node {
		return desktop.RootWithOptions(cx, client, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}
	app := nsgotest.StartApp(t, func(root *core.Scope) { root.SetMainView(view) }, nsgotest.Size(1200, 800), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en", OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(storage))
	if tool != "" {
		Open(app, tool)
	}
	return &Team{app, cl, bot, group, res.Workspace, first, second}
}

// FileChallenge verifies the project directory without supplying the answer in the prompt.
func (a *Team) FileChallenge(t *testing.T) (string, string) {
	t.Helper()
	value := rand.Text()
	if err := os.WriteFile(filepath.Join(a.Workspace.Cwd, "release-id.txt"), []byte(value+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, a.Workspace.Cwd, "add", "release-id.txt")
	fixture.RunGitT(t, a.Workspace.Cwd, "commit", "-m", "Record release identifier")
	return "Read only release-id.txt in the repository root. Reply with just its contents. Do not modify files.", value
}

func (a *Team) WaitForReply(t *testing.T, answer string) protocol.SessionSnapshot {
	t.Helper()
	var result protocol.SessionSnapshot
	a.WaitUntil(150*time.Second, func() bool {
		list, err := a.Client.ListSessions(t.Context(), "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range list {
			if s.LastError != "" {
				t.Fatalf("provider %s: %s", s.Provider, s.LastError)
			}
			if len(s.PendingPermissions) > 0 {
				t.Fatalf("pending %s permission", s.Provider)
			}
			if s.Provider == "codex" && strings.Contains(s.LastAssistantText, answer) {
				result = s
				return true
			}
		}
		return false
	})
	return result
}

func (a *Team) StartTask(t *testing.T, title, prompt string) protocol.SessionSnapshot {
	t.Helper()
	s, err := a.Client.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: a.Workspace.ID, Cwd: a.Workspace.Cwd, Config: protocol.SessionConfig{Title: title, Provider: "codex"}, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Open uses the product tabs or the console view menu.
func Open(app *nsgotest.App, tool string) {
	const wait = 15 * time.Second
	app.WaitUntil(wait, func() bool { return app.Exists("id:workbench-views") || app.Exists("id:client-views") })
	if app.Exists("id:workbench-views") {
		app.Press("id:workbench-views")
	}
	app.WaitFor("id:tool-open-"+tool, wait)
	app.Press("id:tool-open-" + tool)
	app.WaitFor("id:tool-page-"+tool, wait)
}
