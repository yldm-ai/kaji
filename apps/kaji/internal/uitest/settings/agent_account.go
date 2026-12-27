//go:build !js

package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// AgentAccount: a second account of Claude Code is added from its settings, which then open on the new account, with its folder and how to sign in to it. Removing it leaves the folder. Kaji's own agent gets another model service the same way, whose form starts empty.
func AgentAccount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", home)
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, "providers")
	app.WaitFor("id:provider-detail-claude", 5*time.Second)
	app.Press("id:provider-detail-gemini")
	app.WaitFor("id:provider-detail-dialog", 5*time.Second)
	if app.Exists("id:agent-account-name") {
		t.Fatal("an agent with one account only offers another")
	}
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)

	app.Press("id:provider-detail-claude")
	app.WaitFor("id:agent-account-name", 5*time.Second)
	if app.Enabled("id:agent-account-add") {
		t.Fatal("an account without a name can be added")
	}
	app.Type("id:agent-account-name", "Work")
	app.Settle()
	app.Screenshot("agent-account/add")
	app.Press("id:agent-account-add")
	app.WaitFor("id:agent-account-folder >> text:~/.claude-work", 10*time.Second)
	if app.Exists("id:agent-account-name") {
		t.Fatal("the new account offers a further one of itself")
	}
	if !app.Exists("text:CLAUDE_CONFIG_DIR=~/.claude-work claude auth login") && !app.Exists("text:Run on the agent host · CLAUDE_CONFIG_DIR=~/.claude-work claude auth login") {
		t.Fatal("the new account does not say how to sign in")
	}
	app.Settle()
	app.Screenshot("agent-account/added")

	app.Press("id:provider-remove-btn")
	app.WaitForGone("id:provider-detail-claude-work", 5*time.Second)
	if _, err := os.Stat(filepath.Join(home, ".claude-work")); err != nil {
		t.Fatalf("removing the account took its folder: %v", err)
	}

	app.Press("id:provider-detail-kaji")
	app.WaitFor("id:kaji-agent-url", 5*time.Second)
	app.Type("id:agent-account-name", "At home")
	app.Settle()
	app.Screenshot("agent-account/another-service")
	app.Press("id:agent-account-add")
	app.WaitForGone("id:agent-account-name", 10*time.Second)
	app.WaitFor("id:kaji-agent-url", 5*time.Second)
	if got := app.Find("id:kaji-agent-url").Text; got != "" {
		t.Fatalf("the new service starts with the address %q", got)
	}
	app.Press("id:provider-detail-close")
	app.WaitFor("id:provider-detail-kaji-at-home", 5*time.Second)
	app.ScrollIntoView("id:provider-detail-kaji-at-home")
	app.Screenshot("agent-account/two-services")
}
