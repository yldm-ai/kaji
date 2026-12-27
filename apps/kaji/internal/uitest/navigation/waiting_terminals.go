//go:build !js

package navigation

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WaitingTerminals covers an agent in a terminal that waits for the user: the terminal stands in Needs you, on Home and in the sidebar, and in the command center and counts there, opening it ends the wait, and hooks that could not be installed are named in Settings.
func WaitingTerminals(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	// The agents' settings of the computer that runs the test stay as they are; Claude Code's folder is a file, so its hooks cannot be installed.
	agents := t.TempDir()
	blocked := filepath.Join(agents, "claude")
	if err := os.WriteFile(blocked, []byte("no folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", blocked)
	t.Setenv("CODEX_HOME", filepath.Join(agents, "codex"))
	t.Setenv("OPENCODE_CONFIG_DIR", filepath.Join(agents, "opencode"))

	f := startAttentionRankApp(t)
	app := f.app
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	info, err := f.cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: f.idle, Cwd: f.dir, Rows: 24, Cols: 160, Title: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	// The hooks of an agent report with what its terminal's environment holds.
	file := filepath.Join(agents, "activity")
	if err := f.cl.SendTerminalInput(ctx, info.ID, "echo \"$KAJI_TERMINAL_ACTIVITY_URL $KAJI_ACTIVITY_TOKEN\" > '"+file+"'\r"); err != nil {
		t.Fatal(err)
	}
	var env []string
	app.WaitUntil(10*time.Second, func() bool {
		raw, _ := os.ReadFile(file)
		env = strings.Fields(string(raw))
		return len(env) == 2
	})
	report := func(to string) {
		t.Helper()
		body, err := json.Marshal(protocol.TerminalActivityReport{TerminalID: info.ID, Token: env[1], State: to})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Post(env[0], "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("report %s = %d", to, resp.StatusCode)
		}
	}
	count := func(want string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			const id = "id:home-section-count-needs"
			return app.Exists(id) && app.Find(id).Text == want
		})
	}

	app.Post(func() { f.st.Home.Show(false) })
	app.WaitFor("id:home-list", 5*time.Second)
	row := "id:home-terminal-" + info.ID
	before := app.Find("id:home-section-count-needs").Text
	report(protocol.HookActivityRunning)
	app.Settle()
	if app.Exists(row) {
		t.Fatal("a terminal whose agent works waits for nobody")
	}
	report(protocol.HookActivityNeedsInput)
	app.WaitFor(row, 5*time.Second)
	if before != "0" {
		t.Fatalf("%s waited before the terminal did", before)
	}
	count("1")
	if app.Exists("id:home-all-clear") {
		t.Error("Home says all is clear while a terminal waits")
	}
	side := "id:sidebar-terminal-" + info.ID
	app.WaitFor(side, 3*time.Second)
	if app.Exists("id:inbox-all-clear") {
		t.Error("the sidebar says all is clear while a terminal waits")
	}
	fixture.ExpireToasts(app)
	app.Screenshot("waiting-terminals/home")

	app.Post(func() { f.st.CommandOpen.Set(true) })
	app.WaitFor("id:command-center-palette >> text:Terminal needs input", 3*time.Second)
	app.Settle()
	app.Screenshot("waiting-terminals/command-center")
	app.Post(func() { f.st.CommandOpen.Set(false) })
	// In a window the clock stands between two steps, and the search takes the press while it fades.
	app.Advance(time.Second)
	app.Settle()

	app.Press(row)
	fixture.WaitState(t, app, 8*time.Second, func() bool {
		return f.st.SelectedWorkspaceID.GetUntracked() == f.idle && f.st.PaneOpen(state.PaneTerminal)
	})
	app.Post(func() { f.st.Home.Show(false) })
	app.WaitFor("id:home-list", 5*time.Second)
	app.WaitForGone(row, 5*time.Second)
	app.WaitForGone(side, 5*time.Second)
	app.WaitFor("id:inbox-all-clear", 3*time.Second)
	count("0")

	// The hooks: Settings names the ones that failed and forgets them once they work.
	app.Post(func() { f.st.OpenSetting("general.terminal-hooks") })
	app.WaitFor("id:settings-terminal-hooks-switch", 5*time.Second)
	app.Press("id:settings-terminal-hooks-switch")
	app.WaitFor("text:/Some hooks could not be changed: claude hooks/", 5*time.Second)
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		on := fixture.ReadState(app, f.st.DaemonConfig.GetUntracked).EnableTerminalAgentHooks
		app.Press("id:settings-terminal-hooks-switch")
		fixture.WaitState(t, app, 5*time.Second, func() bool { return f.st.DaemonConfig.GetUntracked().EnableTerminalAgentHooks != on })
	}
	app.WaitForGone("text:/Some hooks could not be changed/", 5*time.Second)
}
