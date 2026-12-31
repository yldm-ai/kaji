//go:build !js

package plugins

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// startingPlugin installs a plugin whose server is not ready before the file "go" exists, and returns once that server runs. installed is closed when the installation returns.
func startingPlugin(t *testing.T, mgr *Manager) (dir string, installed chan struct{}) {
	t.Helper()
	dir = t.TempDir()
	for name, text := range map[string]string{
		"kaji-plugin.yaml": "id: slow\nname: Slow\nserver:\n  command: [/bin/sh, server.sh]\n",
		"server.sh":        "echo $$ >> started\n[ -e go ] && echo '{\"type\":\"ready\"}'\ncat > /dev/null\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mgr.InitGlobalEnabled(true)
	installed = make(chan struct{})
	go func() {
		defer close(installed)
		_, _ = mgr.InstallFromDirectory(dir)
	}()
	waitFor(t, "the server to run", func() bool {
		_, err := os.Stat(filepath.Join(dir, "started"))
		return err == nil
	})
	return dir, installed
}

func TestReloadOfAStartingPluginStartsIt(t *testing.T) {
	mgr, _ := newTestManager(t)
	dir, installed := startingPlugin(t, mgr)
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Reload("slow")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != protocol.PluginStatusRunning {
		t.Fatalf("the reloaded plugin is %q %s", p.Status, p.StatusError)
	}
	select {
	case <-installed:
	case <-time.After(10 * time.Second):
		t.Fatal("the first start still waits for a server that was stopped")
	}
}

func TestCloseEndsAStartingPlugin(t *testing.T) {
	mgr, _ := newTestManager(t)
	_, installed := startingPlugin(t, mgr)
	mgr.Close()
	select {
	case <-installed:
	case <-time.After(10 * time.Second):
		t.Fatal("the server that was starting runs on")
	}
	if n := len(mgr.running()); n != 0 {
		t.Fatalf("%d servers run after the end", n)
	}
	p, _ := mgr.get("slow")
	if err := mgr.startPlugin(p); err != nil || len(mgr.running()) != 0 {
		t.Fatalf("a server started after the end: %v", err)
	}
}
