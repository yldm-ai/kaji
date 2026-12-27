//go:build !js

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The app sends all settings back with the one that was changed in it.
func TestSettingFromAClientKeepsAnEditOfTheFile(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), "turn_stall_minutes: ", "turn_stall_minutes: 1", 1)
	if edited == string(b) {
		t.Fatalf("no turn_stall_minutes in\n%s", b)
	}
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	want := cfg.TurnStallMinutes
	cfg.KeepAwake = protocol.KeepAwakeOff
	saved, err := cl.SetDaemonConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if saved.KeepAwake != protocol.KeepAwakeOff || saved.TurnStallMinutes == want {
		t.Errorf("keep_awake = %q, turn_stall_minutes = %d", saved.KeepAwake, saved.TurnStallMinutes)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "turn_stall_minutes: 1") {
		t.Errorf("the edit is gone: %v\n%s", err, b)
	}
}
