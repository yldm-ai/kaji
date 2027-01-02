package devices

import (
	"os"
	"path/filepath"
	"testing"
)

// The daemons of tests do not ask for the simulators of the computer, which a daemon otherwise does.
func TestDevicesAreNotAskedForWhenOff(t *testing.T) {
	dir := t.TempDir()
	bin, asked := filepath.Join(dir, "usr", "bin"), filepath.Join(dir, "asked")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "simctl"), []byte("#!/bin/sh\necho yes > '"+asked+"'\necho '{\"devices\":{}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVELOPER_DIR", dir)
	for _, c := range []struct {
		setting string
		asks    bool
	}{{"off", false}, {"", true}} {
		t.Setenv(OffEnv, c.setting)
		all := New("", t.TempDir())
		all.Displays()
		if got := all.Simulators.List(t.Context()); !c.asks && len(got) != 0 {
			t.Errorf("with %q there are %v", c.setting, got)
		}
		if _, err := os.Stat(asked); (err == nil) != c.asks {
			t.Errorf("with %q simctl was asked: %v, want %v", c.setting, err == nil, c.asks)
		}
	}
}
