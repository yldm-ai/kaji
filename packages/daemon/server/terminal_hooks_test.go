//go:build !js

package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// Hooks that cannot be installed are named to the clients until a later change works, and a client cannot set the message.
func TestTerminalAgentHooksThatFailAreReported(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "claude")
	if err := os.WriteFile(blocked, []byte("no folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", blocked)
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	t.Setenv("OPENCODE_CONFIG_DIR", filepath.Join(dir, "opencode"))
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.EnableTerminalAgentHooks, cfg.TerminalAgentHooksError = false, "made up"
	if cfg, err = cl.SetDaemonConfig(t.Context(), cfg); err != nil || cfg.TerminalAgentHooksError != "" {
		t.Fatalf("before the hooks were installed: %q, %v", cfg.TerminalAgentHooksError, err)
	}
	cfg.EnableTerminalAgentHooks = true
	if cfg, err = cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.TerminalAgentHooksError; !strings.HasPrefix(got, "claude hooks: ") || strings.Contains(got, "codex") || !cfg.EnableTerminalAgentHooks {
		t.Fatalf("after Claude Code's hooks failed: %q, enabled %v", got, cfg.EnableTerminalAgentHooks)
	}
	if again, err := cl.GetDaemonConfig(t.Context()); err != nil || again.TerminalAgentHooksError != cfg.TerminalAgentHooksError {
		t.Fatalf("another client reads %q, %v", again.TerminalAgentHooksError, err)
	}

	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{false, true} {
		cfg.EnableTerminalAgentHooks = on
		if cfg, err = cl.SetDaemonConfig(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.TerminalAgentHooksError != "" {
		t.Fatalf("the hooks are installed now, and the daemon still says %q", cfg.TerminalAgentHooksError)
	}
}
