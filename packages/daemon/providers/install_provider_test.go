//go:build unix && !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func registryInstalling(t *testing.T, command string) *Registry {
	t.Helper()
	r := NewRegistry(protocol.DaemonConfig{})
	r.Register(NewACPProvider(ACPProviderSpec{ID: "installed", Label: "Installed", Command: "kaji-no-such-program", InstallCommand: command}, protocol.ProviderUserConf{}))
	return r
}

// TestInstallerThatLeavesAProcessBehindIsNotWaitedFor installs with a command that starts a server in the background, which keeps the command's output open.
func TestInstallerThatLeavesAProcessBehindIsNotWaitedFor(t *testing.T) {
	started := time.Now()
	out, err := registryInstalling(t, "sleep 25 & echo installed").InstallProvider(t.Context(), "installed")
	if err != nil || out != "installed" {
		t.Fatalf("install = %q, %v", out, err)
	}
	if took := time.Since(started); took > 15*time.Second {
		t.Fatalf("the installation ended after %v, with the process it left behind", took)
	}
}

func TestInstallerThatIsStoppedLeavesNothingRunning(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := registryInstalling(t, "sleep 25 & echo $! > '"+pidFile+"'; wait")
	ended := make(chan error, 1)
	go func() {
		_, err := r.InstallProvider(ctx, "installed")
		ended <- err
	}()
	pid := 0
	for deadline := time.Now().Add(20 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the installer did not start")
		}
		b, _ := os.ReadFile(pidFile)
		if strings.HasSuffix(string(b), "\n") {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	cancel()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("an installation that was stopped counts as done")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the installation goes on after it was stopped")
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a program of the installer goes on running")
		}
	}
}
