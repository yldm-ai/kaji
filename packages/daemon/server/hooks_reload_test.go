package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/workspace/terminal/agenthooks"
)

// `kaji daemon config set` writes config.yaml and has the daemon read it again. It said "applied" while the hooks were installed only by the next start, and removed by none.
func TestReloadAppliesTerminalAgentHooks(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	for _, dir := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "OPENCODE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(dir, filepath.Join(user, dir))
	}
	home, ctx := t.TempDir(), context.Background()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	for _, on := range []bool{true, false} {
		mgr, err := config.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.SetConfigValue("enable_terminal_agent_hooks", on); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.ReloadDaemonConfig(ctx); err != nil {
			t.Fatal(err)
		}
		for _, p := range agenthooks.Providers {
			if got := p.Installed(agenthooks.Options{}); got != on {
				b, _ := os.ReadFile(p.ConfigPath(agenthooks.Options{}))
				t.Errorf("%s hooks installed = %v with the setting %v: %s", p.ID, got, on, b)
			}
		}
	}
}
