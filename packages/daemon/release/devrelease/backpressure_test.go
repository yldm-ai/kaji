//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
)

func TestRolloutBuildMarkerLifecycleAndStaleCleanup(t *testing.T) {
	dir := t.TempDir()
	origAlive := pidAlive
	t.Cleanup(func() { pidAlive = origAlive })

	alivePID := 424242
	pidAlive = func(pid int) bool { return pid == alivePID }

	done, err := MarkRolloutBuild(dir, ActiveRollout{PID: alivePID, Commit: "abcdef1234567890", Version: "0.2.4.105", Stage: "build"})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ActiveRolloutBuild(dir)
	if !ok || got.PID != alivePID || got.Version != "0.2.4.105" {
		t.Fatalf("ActiveRolloutBuild = (%+v, %v), want pid=%d", got, ok, alivePID)
	}

	// Dead PID marker is treated as inactive and cleaned up.
	pidAlive = func(int) bool { return false }
	if _, ok := ActiveRolloutBuild(dir); ok {
		t.Fatal("stale marker reported active")
	}
	if _, err := os.Stat(RolloutBuildingPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("stale marker not removed: %v", err)
	}

	// Live cleanup removes marker cleanly.
	pidAlive = func(pid int) bool { return pid == alivePID }
	done, err = MarkRolloutBuild(dir, ActiveRollout{PID: alivePID, Commit: "abcdef1234567890"})
	if err != nil {
		t.Fatal(err)
	}
	done()
	if _, ok := ActiveRolloutBuild(dir); ok {
		t.Fatal("marker still active after cleanup")
	}
}

func TestAssessLocalBuildBackpressure(t *testing.T) {
	home := t.TempDir()
	origAlive := pidAlive
	t.Cleanup(func() { pidAlive = origAlive })
	pidAlive = func(pid int) bool { return pid == 99999 }

	okLoad := 2.0
	severeLoad := 45.0
	healthyHost := func() resources.HostState { return resources.HostState{Cores: 10, Load1: &okLoad} }
	severeHost := func() resources.HostState { return resources.HostState{Cores: 10, Load1: &severeLoad} }
	noSim := func() (string, bool) { return "", false }
	busySim := func() (string, bool) { return "iOS simulator test (YldmKeyboardTestHost) is running", true }

	if err := assessLocalBuildBackpressure(home, noSim, healthyHost); err != nil {
		t.Fatalf("healthy host deferred: %v", err)
	}

	if err := assessLocalBuildBackpressure(home, noSim, severeHost); !IsDeferred(err) || !strings.Contains(err.Error(), "CPU pressure is severe") {
		t.Fatalf("severe host error = %v, want deferred CPU pressure", err)
	}

	if err := assessLocalBuildBackpressure(home, busySim, healthyHost); !IsDeferred(err) || !strings.Contains(err.Error(), "YldmKeyboardTestHost") {
		t.Fatalf("simulator busy error = %v, want deferred YldmKeyboardTestHost", err)
	}

	done, err := MarkRolloutBuild(filepath.Join(home, "rollouts"), ActiveRollout{PID: 99999, Version: "0.2.4.105"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if err := assessLocalBuildBackpressure(home, noSim, healthyHost); !IsDeferred(err) || !strings.Contains(err.Error(), "rollout build 0.2.4.105") {
		t.Fatalf("active rollout error = %v, want deferred rollout build", err)
	}
}

func TestStorePackDefersUnlessForced(t *testing.T) {
	store := Store{
		Root: filepath.Join(t.TempDir(), "daemon-builds"),
		Backpressure: func(context.Context) error {
			return DeferredError{Reason: "host CPU pressure is severe (load 40.0 on 10 cores)", Wait: "wait for load to drop"}
		},
	}
	if _, err := store.PackDaemon(t.Context(), t.TempDir(), "HEAD"); !IsDeferred(err) || !strings.Contains(err.Error(), "CPU pressure is severe") {
		t.Fatalf("PackDaemon error = %v, want deferred error", err)
	}
	if _, err := store.Pack(t.Context(), t.TempDir(), "HEAD"); !IsDeferred(err) || !strings.Contains(err.Error(), "CPU pressure is severe") {
		t.Fatalf("Pack error = %v, want deferred error", err)
	}

	// With Force=true, backpressure is bypassed and execution reaches Resolve (which fails on non-git dir, not DeferredError).
	store.Force = true
	if _, err := store.PackDaemon(t.Context(), t.TempDir(), "HEAD"); err == nil || IsDeferred(err) {
		t.Fatalf("PackDaemon with Force=true error = %v, want non-deferred git error", err)
	}
}

// TestADeferredBuildSaysHowToGoOn holds the flag to the message of the CLI. The app shows Plain, as it has no flag to rerun with.
func TestADeferredBuildSaysHowToGoOn(t *testing.T) {
	load := 45.0
	err := assessLocalBuildBackpressure(t.TempDir(), nil, func() resources.HostState { return resources.HostState{Cores: 10, Load1: &load} })
	var deferred DeferredError
	if !errors.As(err, &deferred) || !strings.HasSuffix(err.Error(), "; wait for load to drop or rerun with --force") {
		t.Fatalf("a deferred build says %q", err)
	}
	if got := deferred.Plain(); strings.Contains(got, "--force") || !strings.HasSuffix(got, "; wait for load to drop") {
		t.Fatalf("a deferred build of the app says %q", got)
	}
}
