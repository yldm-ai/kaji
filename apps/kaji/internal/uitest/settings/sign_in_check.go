//go:build !js

package settings

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// claudeWithAccount is signed in while the file account is beside it, and notes each command it is given in the file asked.
const claudeWithAccount = `#!/bin/sh
echo "$*" >> "$KAJI_TEST_ACCOUNT/asked"
case "$1" in
--version) echo "2.1.358 (Claude Code)";;
auth)
  if [ -e "$KAJI_TEST_ACCOUNT/account" ]; then echo '{"loggedIn": true}'; exit 0; fi
  if [ "$2" = login ]; then echo 'This account has been disabled.'; exit 1; fi
  echo '{"loggedIn": false}'; exit 1;;
*) exit 1;;
esac
`

// SignInCheck covers a new user whose agent is installed but not signed in: Home says so by itself before the first task, leads to that agent's sign-in, and stops saying it once the agent is signed in.
func SignInCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	bin, account := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(claudeWithAccount), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_TEST_ACCOUNT", account)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	path := bin + ":" + os.Getenv("PATH")
	t.Setenv("PATH", path)
	d := fixture.StartTestDaemon(t)
	t.Setenv("PATH", path)
	fixture.SetUpCompany(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	// Claude Code is the only agent: another one that this computer has would take over new work, as Claude Code is not signed in.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	agents, err := cl.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = map[string]protocol.ProviderUserConf{}
	for _, p := range agents {
		if p.Provider != "claude" {
			cfg.Providers[p.Provider] = protocol.ProviderUserConf{Disabled: true}
		}
	}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "sign-in-check-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpdateSessionPreferences(ctx, protocol.SessionPreferenceChange{Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	// The daemon says so too, which keeps the agent from being chosen for anything new.
	if p, err := cl.RefreshProvider(ctx, "claude"); err != nil || !p.SignedOut || p.Status != protocol.ProviderStatusUnavailable {
		t.Fatalf("the daemon says %s, signed out %v (%v)", p.Status, p.SignedOut, err)
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings")
	})
	app.Key("mod+8")
	app.WaitFor("id:home-dispatch-input", 10*time.Second)
	texts := locales.In("en")
	app.WaitFor("id:agent-signed-out >> text:"+texts.AgentSignedOut("Claude Code"), 15*time.Second)
	app.Settle()
	app.Screenshot("sign-in-check/home")

	app.Press("id:agent-signed-out-login")
	app.WaitFor("id:provider-detail-dialog >> id:onboarding-agent-login", 10*time.Second)
	app.WaitFor("id:provider-detail-dialog >> text:"+texts.AgentSignedOut("Claude Code"), 10*time.Second)
	if app.Exists("id:onboarding-agent-install") {
		t.Error("an installed agent is offered for installation")
	}
	app.Settle()
	app.Screenshot("sign-in-check/agent-details")

	// A refused sign-in keeps the terminal, as only the agent's command says why.
	app.Press("id:onboarding-agent-login")
	app.WaitFor("id:provider-detail-dialog >> text:"+texts.ShellAgentNotSignedIn(), 10*time.Second)
	if !app.Exists("id:onboarding-login-terminal") {
		t.Error("the terminal of a refused sign-in is gone with its reason")
	}
	app.Settle()
	app.Screenshot("sign-in-check/refused")
	app.Press("id:onboarding-agent-close-login")
	app.WaitForGone("id:onboarding-login-terminal", 3*time.Second)

	if err := os.WriteFile(filepath.Join(account, "account"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:onboarding-agent-auth-status")
	app.WaitFor("id:provider-detail-dialog >> text:"+texts.ShellAgentSignedIn(), 10*time.Second)
	// The agent is ready again at once, without waiting for the daemon's next look.
	app.WaitFor("id:provider-status-claude >> text:"+texts.SettingsProviderAvailable(), 10*time.Second)
	app.Key("escape")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Key("mod+8")
	app.WaitFor("id:home-dispatch-input", 10*time.Second)
	if app.Exists("id:agent-signed-out") {
		t.Error("Home still says that the agent is not signed in")
	}
	// Home asked once, the details twice, by themselves and by the button, and the daemon before and after it. None of it was a prompt.
	asked, err := os.ReadFile(filepath.Join(account, "asked"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(asked), "auth status\n"); n != 5 {
		t.Errorf("the agent was asked %d times:\n%s", n, asked)
	}
}
