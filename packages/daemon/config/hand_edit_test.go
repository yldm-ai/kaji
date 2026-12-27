//go:build !js

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// editFile replaces old by new in config.yaml, as a user does in an editor.
func editFile(t *testing.T, path, old, new string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("no %q in\n%s", old, b)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSavingASettingKeepsAnEditOfTheFile(t *testing.T) {
	home := t.TempDir()
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config.yaml")
	editFile(t, path, "swarm_max_tasks: 32", "swarm_max_tasks: 12")
	saved, err := m.UpdateConfig(func(c *protocol.DaemonConfig) { c.KeepAwake = protocol.KeepAwakeOff })
	if err != nil {
		t.Fatal(err)
	}
	again, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]protocol.DaemonConfig{"daemon": saved, "config.yaml": again.Config()} {
		if c.SwarmMaxTasks != 12 || c.KeepAwake != protocol.KeepAwakeOff {
			t.Errorf("%s: swarm_max_tasks = %v, keep_awake = %v", name, c.SwarmMaxTasks, c.KeepAwake)
		}
	}

	// An edit that is not finished is not replaced either.
	if err := os.WriteFile(path, []byte("keep_awake: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateConfig(func(c *protocol.DaemonConfig) { c.KeepAwake = protocol.KeepAwakeSession }); err == nil {
		t.Error("a setting was saved over a config.yaml that cannot be read")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "keep_awake: [\n" {
		t.Errorf("config.yaml = %q, %v", b, err)
	}
}

func TestALinkedConfigFileStaysALink(t *testing.T) {
	home, target := t.TempDir(), filepath.Join(t.TempDir(), "kaji.yaml")
	if _, err := Open(home); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config.yaml")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateConfig(func(c *protocol.DaemonConfig) { c.KeepAwake = protocol.KeepAwakeOff }); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetConfigValue("session_max_cost_usd", 12); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(path); err != nil || to != target {
		t.Errorf("config.yaml is no link to the file of the user anymore: %q, %v", to, err)
	}
	b, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(b), "session_max_cost_usd: 12") {
		t.Errorf("the linked file does not have the setting: %v\n%s", err, b)
	}

	// The daemon does not begin anew while the file is out of reach.
	if err := os.Rename(target, target+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(home); err == nil {
		t.Error("opened without the settings of the linked file")
	}
	if _, err := os.Readlink(path); err != nil {
		t.Errorf("the link is gone: %v", err)
	}
}
