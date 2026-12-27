package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAgentIdleMinutesSetting(t *testing.T) {
	home := t.TempDir()
	// A config.yaml from before the setting gets the default.
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("listen_addr: 127.0.0.1:6767\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().AgentIdleRelease(); got != protocol.DefaultAgentIdleMinutes*time.Minute {
		t.Fatalf("default = %s", got)
	}
	for _, bad := range []string{"-1", "1441"} {
		if _, err := mgr.SetConfigValue("agent_idle_minutes", ParseConfigScalar(bad)); err == nil {
			t.Fatalf("accepted agent_idle_minutes %s", bad)
		}
	}
	if _, err := mgr.SetConfigValue("agent_idle_minutes", ParseConfigScalar("0")); err != nil {
		t.Fatal(err)
	}
	if cfg, err := mgr.Reload(); err != nil || cfg.AgentIdleRelease() >= 0 {
		t.Fatalf("0 releases agents after %s, %v", cfg.AgentIdleRelease(), err)
	}
}
