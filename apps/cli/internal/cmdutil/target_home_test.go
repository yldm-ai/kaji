//go:build !js

package cmdutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

func TestDaemonOfAHomeWhoseConfigIsRefused(t *testing.T) {
	old := FlagHome
	t.Cleanup(func() { FlagHome = old })
	FlagHome = t.TempDir()
	if err := os.WriteFile(filepath.Join(FlagHome, "config.yaml"), []byte("session_max_cost_usd: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if url, err := localWSURL(); err == nil {
		t.Fatalf("no daemon runs, but the target is %s", url)
	}
	if err := os.WriteFile(filepath.Join(FlagHome, "config.yaml"), []byte("agent_computer_use: false\nlisten_addr: 127.0.0.1:4321\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if url, err := localWSURL(); err != nil || url != "ws://127.0.0.1:4321/ws" {
		t.Fatalf("target with the config of an earlier version = %s, %v", url, err)
	}
	mgr, err := config.OpenRecords(FlagHome)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: "127.0.0.1:1234"}); err != nil {
		t.Fatal(err)
	}
	if url, err := localWSURL(); err != nil || url != "ws://127.0.0.1:1234/ws" {
		t.Fatalf("target = %s, %v", url, err)
	}
}

func TestLookingForTheDaemonMakesNoHome(t *testing.T) {
	old := FlagHome
	t.Cleanup(func() { FlagHome = old })
	FlagHome = filepath.Join(t.TempDir(), "none")
	if url, err := localWSURL(); err != nil || url != "ws://127.0.0.1:6767/ws" {
		t.Fatalf("target = %s, %v", url, err)
	}
	if _, err := os.Stat(FlagHome); !os.IsNotExist(err) {
		t.Fatalf("it made the home (%v)", err)
	}
}

// A daemon that listens on every address, as in the Docker image, refuses what only its own computer may do to a request for the wildcard.
func TestDaemonOnEveryAddressIsCalledOnLoopback(t *testing.T) {
	old := FlagHome
	t.Cleanup(func() { FlagHome = old })
	FlagHome = t.TempDir()
	mgr, err := config.OpenRecords(FlagHome)
	if err != nil {
		t.Fatal(err)
	}
	for listen, want := range map[string]string{
		"[::]:6767":        "ws://[::1]:6767/ws",
		"0.0.0.0:6767":     "ws://127.0.0.1:6767/ws",
		"192.168.0.4:6767": "ws://192.168.0.4:6767/ws",
	} {
		if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: listen}); err != nil {
			t.Fatal(err)
		}
		if url, err := localWSURL(); err != nil || url != want {
			t.Errorf("listening on %s, target = %s, %v; want %s", listen, url, err, want)
		}
	}
}
