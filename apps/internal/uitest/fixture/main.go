//go:build !js

package fixture

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
)

// Main runs the tests of a client, whose TestMain is one call to it.
func Main(m *testing.M) {
	if office.AnswerFormulas() {
		return
	}
	// A test run from a Kaji session inherits the home of the daemon that serves it, which the CLI a test starts would then use. The others lead past ownHome to what the user keeps for the shell and the agents.
	for _, name := range []string{"KAJI_HOME", "PASEO_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_SESSION_DIR", "XDG_CONFIG_HOME", "ZDOTDIR"} {
		_ = os.Unsetenv(name)
	}
	// Test daemons list providers, which would start catalog probes of every coding agent CLI installed on this machine (`opencode acp`, `codex app-server`, ...). Tests that need discovery run it explicitly.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// Metadata generation (workspace and session naming, diff file order, commit drafts) would otherwise pick a coding agent CLI installed on this machine in Automatic mode. Tests that exercise it configure a fake provider as a Manual list.
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	nsgotest.MainFunc(func() int {
		remove, err := ownTemp()
		if err != nil {
			fmt.Fprintln(os.Stderr, "a temporary directory for the tests:", err)
			return 1
		}
		defer remove()
		remove, err = ownHome()
		if err != nil {
			fmt.Fprintln(os.Stderr, "a home for the tests:", err)
			return 1
		}
		defer remove()
		remove, err = standInAgents()
		if err != nil {
			fmt.Fprintln(os.Stderr, "stand-ins for the agents:", err)
			return 1
		}
		defer remove()
		return m.Run()
	})
}

// LiveCodex uses an explicitly selected login only for the duration of a live test. The test daemon and home remain isolated.
func LiveCodex(t *testing.T) {
	t.Helper()
	if os.Getenv("KAJI_LIVE_CODEX_GUI") != "1" {
		t.Skip("set KAJI_LIVE_CODEX_GUI=1 to exercise a signed-in Codex CLI")
	}
	dir := os.Getenv("KAJI_LIVE_CODEX_HOME")
	if !filepath.IsAbs(dir) {
		t.Fatal("set KAJI_LIVE_CODEX_HOME to the absolute path of the signed-in Codex home")
	}
	t.Setenv("CODEX_HOME", dir)
}

// standInAgents keeps the test daemons from the agents installed on this computer. One that a daemon asked for its version still writes into the home of a test while that is removed. The tests that a user starts for a real agent need it, and a phone has none.
func standInAgents() (remove func(), err error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" || os.Getenv("KAJI_LIVE_CODEX_GUI") == "1" || os.Getenv("KAJI_LIVE_CLAUDE_GUI") == "1" {
		return func() {}, nil
	}
	return daemontest.StandInAgents()
}

// ownTemp gives the tests a temporary directory of their own, where the demo projects that they make go with it. An app on a phone has one that is only its own.
func ownTemp() (remove func(), err error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return func() {}, nil
	}
	return daemontest.OwnTemp()
}

// ownHome gives the tests a home folder of their own, and remove takes it away. Their daemons would otherwise list the agent sessions, skills and settings of whoever runs them, which change results and show in pictures. A test that needs something in the home sets one itself. A phone has no user's home.
func ownHome() (remove func(), err error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return func() {}, nil
	}
	// The tests that build with Go use the caches and settings of the real home.
	names := []string{"GOENV", "GOPATH", "GOMODCACHE", "GOCACHE"}
	if out, err := exec.Command("go", append([]string{"env"}, names...)...).Output(); err == nil {
		for i, value := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			_ = os.Setenv(names[i], strings.TrimSpace(value))
		}
	}
	home, err := os.MkdirTemp("", "kaji-home-")
	if err != nil {
		return nil, err
	}
	remove = func() { _ = os.RemoveAll(home) }
	for name, text := range map[string]string{
		".gitconfig": "[user]\n\tname = Kaji\n\temail = kaji@example.com\n",
		// Without one zsh asks a new user what to put there.
		".zshrc": "",
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			remove()
			return nil, err
		}
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	return remove, nil
}
