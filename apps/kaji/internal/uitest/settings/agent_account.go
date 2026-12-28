//go:build !js

package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// AgentAccount: a second account of Claude Code is added from its settings, which then open on the new account, with its folder and how to sign in to it. Removing it leaves the folder. Kaji's own agent gets another model service the same way, whose form starts empty.
func AgentAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	home, bin := t.TempDir(), t.TempDir()
	// The first account has a sign-in of its own, which has to make way for the one of the second.
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho '2.1.358 (Claude Code)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", home)
	// Only the stand-in is installed: a real agent of this computer would still write into the home folder while the test removes it.
	path := bin + ":/usr/bin:/bin"
	t.Setenv("PATH", path)
	d := fixture.StartTestDaemon(t)
	t.Setenv("PATH", path)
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
	app.WaitFor("id:provider-detail-dialog >> text:claude auth login", 5*time.Second)
	if app.Enabled("id:agent-account-add") {
		t.Fatal("an account without a name can be added")
	}
	// An account whose folder cannot be made says why, and leaves the form as it was.
	if err := os.WriteFile(filepath.Join(home, ".claude-held"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	app.Type("id:agent-account-name", "Held")
	app.Press("id:agent-account-add")
	app.WaitFor("id:provider-detail-dialog >> text:"+locales.In("en").AgentAccountFolderFailed(), 10*time.Second)
	app.Settle()
	app.Screenshot("agent-account/refused")
	app.Clear("id:agent-account-name")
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
