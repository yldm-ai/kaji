package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every config was saved with the remote desktop off, its old default. Desktop OSes and cloud nodes get it once, and whoever switches it off after that has the last word.
func TestRemoteDesktopDefaultIsAppliedOnce(t *testing.T) {
	realOS := goos
	realCloud := isCloudNode
	t.Cleanup(func() {
		goos = realOS
		isCloudNode = realCloud
	})
	for _, tc := range []struct {
		name  string
		os    string
		cloud bool
	}{
		{"darwin", "darwin", false},
		{"windows", "windows", false},
		{"linux", "linux", false},
		{"linux-cloud", "linux", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			goos = tc.os
			isCloudNode = func() bool { return tc.cloud }
			testRemoteDesktopDefaultIsAppliedOnce(t, tc.cloud)
		})
	}
}

func testRemoteDesktopDefaultIsAppliedOnce(t *testing.T, cloud bool) {
	want := protocol.RemoteDesktopDefaultFor(goos, cloud)
	wantVersion := 1
	if cloud {
		wantVersion = 2
	}
	fresh, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.Config(); got.RemoteDesktop != want || got.RemoteDesktopVersion != wantVersion {
		t.Fatalf("new config: remote desktop %v, version %d (want %v, %d)", got.RemoteDesktop, got.RemoteDesktopVersion, want, wantVersion)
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
	// The file has it too, so that a daemon started from it later agrees.
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), fmt.Sprintf("remote_desktop: %v\n", want)) || !strings.Contains(string(raw), fmt.Sprintf("remote_desktop_version: %d\n", wantVersion)) {
		t.Fatalf("the migrated file says\n%s", raw)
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
	if got := mgr.Config(); got.RemoteDesktop || got.RemoteDesktopVersion != wantVersion {
		t.Fatalf("switched off, then remote desktop %v, version %d", got.RemoteDesktop, got.RemoteDesktopVersion)
	}
	if cloud {
		// An existing cloud node that previously ran v1 migration (off) also gets enabled once under v2.
		v1Home := t.TempDir()
		if err := os.WriteFile(filepath.Join(v1Home, "config.yaml"), []byte("listen_addr: 127.0.0.1:6767\nremote_desktop: false\nremote_desktop_version: 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		v1Mgr, err := Open(v1Home)
		if err != nil {
			t.Fatal(err)
		}
		if got := v1Mgr.Config(); !got.RemoteDesktop || got.RemoteDesktopVersion != 2 {
			t.Fatalf("v1 cloud config: remote desktop %v, version %d (want true, 2)", got.RemoteDesktop, got.RemoteDesktopVersion)
		}
	}
}
