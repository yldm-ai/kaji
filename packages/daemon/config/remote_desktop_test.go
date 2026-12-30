package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every config was saved with the remote desktop off, its old default. A computer that people sit at gets it once, and whoever switches it off after that has the last word.
func TestRemoteDesktopDefaultIsAppliedOnce(t *testing.T) {
	want := protocol.RemoteDesktopByDefault(runtime.GOOS)
	fresh, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.Config(); got.RemoteDesktop != want || got.RemoteDesktopVersion == 0 {
		t.Fatalf("new config: remote desktop %v, version %d", got.RemoteDesktop, got.RemoteDesktopVersion)
	}

	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("listen_addr: 127.0.0.1:6767\nremote_desktop: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().RemoteDesktop; got != want {
		t.Fatalf("old config: remote desktop %v, want %v", got, want)
	}
	// A client saves the config as it knows it, without the marker.
	next := mgr.Config()
	next.RemoteDesktop, next.RemoteDesktopVersion = false, 0
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { *c = next }); err != nil {
		t.Fatal(err)
	}
	if mgr, err = Open(home); err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config(); got.RemoteDesktop || got.RemoteDesktopVersion == 0 {
		t.Fatalf("switched off, then remote desktop %v, version %d", got.RemoteDesktop, got.RemoteDesktopVersion)
	}
}
