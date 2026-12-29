package server

import (
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

func TestLogNamesASettingWithoutEffect(t *testing.T) {
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetConfigValue("require_protected_security", false); err != nil {
		t.Fatal(err)
	}
	d := startTestDaemon(t, home)
	log, err := os.ReadFile(d.cfgMgr.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "require_protected_security has no effect") || strings.Contains(string(log), "serve_web_ui") {
		t.Errorf("log:\n%s", log)
	}
}
