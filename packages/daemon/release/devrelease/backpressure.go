//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
)

// DeferredError reports that a non-urgent local build was paused/deferred by host backpressure with a plain reason.
type DeferredError struct {
	Reason string
	// Wait is what the user can wait for instead of building now.
	Wait string
}

// Error is worded for the commands of the CLI, which all take --force. Plain is for the rest.
func (e DeferredError) Error() string {
	return e.Plain() + " or rerun with --force"
}

// Plain is the error without a word about --force, for the app, which has no such flag.
func (e DeferredError) Plain() string {
	return "local build deferred: " + e.Reason + "; " + e.Wait
}

// IsDeferred reports whether err indicates a build was deferred by host backpressure.
func IsDeferred(err error) bool {
	return errors.As(err, new(DeferredError))
}

// ActiveRollout describes a rollout build currently running in a rollout directory.
type ActiveRollout struct {
	PID       int       `json:"pid"`
	Commit    string    `json:"commit,omitempty"`
	Version   string    `json:"version,omitempty"`
	Stage     string    `json:"stage,omitempty"`
	StartedAt time.Time `json:"startedAt"`
}

// RolloutBuildingPath returns the path of the active-rollout marker inside rolloutDir.
func RolloutBuildingPath(rolloutDir string) string {
	return filepath.Join(rolloutDir, "building.json")
}

// MarkRolloutBuild writes an active-rollout marker into rolloutDir and returns a cleanup function that removes it when done.
func MarkRolloutBuild(rolloutDir string, info ActiveRollout) (func(), error) {
	if rolloutDir == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(rolloutDir, 0o700); err != nil {
		return func() {}, err
	}
	if info.PID <= 0 {
		info.PID = os.Getpid()
	}
	if info.StartedAt.IsZero() {
		info.StartedAt = time.Now().UTC()
	}
	path := RolloutBuildingPath(rolloutDir)
	if err := WriteJSON(path, info); err != nil {
		return func() {}, err
	}
	pid := info.PID
	return func() {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		var cur ActiveRollout
		if json.Unmarshal(data, &cur) == nil && cur.PID == pid {
			_ = os.Remove(path)
		}
	}, nil
}

// pidAlive is replaced in tests to simulate live or stale rollout PIDs.
var pidAlive = func(pid int) bool {
	if pid <= 0 {
		return false
	}
	ok, err := process.PidExists(int32(pid))
	return err == nil && ok
}

// ActiveRolloutBuild returns the currently running rollout build in rolloutDir, or false if none is active. Stale markers whose PID exited are removed.
func ActiveRolloutBuild(rolloutDir string) (ActiveRollout, bool) {
	if rolloutDir == "" {
		return ActiveRollout{}, false
	}
	path := RolloutBuildingPath(rolloutDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return ActiveRollout{}, false
	}
	var info ActiveRollout
	if err := json.Unmarshal(data, &info); err != nil || info.PID <= 0 {
		_ = os.Remove(path)
		return ActiveRollout{}, false
	}
	if !pidAlive(info.PID) {
		_ = os.Remove(path)
		return ActiveRollout{}, false
	}
	return info, true
}

// ActiveRolloutInHome checks whether a rollout build is active under <home>/rollouts.
func ActiveRolloutInHome(home string) (ActiveRollout, bool) {
	if home == "" {
		return ActiveRollout{}, false
	}
	return ActiveRolloutBuild(filepath.Join(home, "rollouts"))
}

// MarkNoIndex places a .metadata_never_index file in dir on macOS so Spotlight does not index ephemeral build and check trees.
func MarkNoIndex(dir string) {
	if runtime.GOOS != "darwin" || dir == "" {
		return
	}
	path := filepath.Join(dir, ".metadata_never_index")
	if _, err := os.Stat(path); err == nil {
		return
	}
	_ = os.WriteFile(path, nil, 0o600)
}

// EffectiveBuildProcs caps requested Go build parallelism by current host CPU/memory pressure.
func EffectiveBuildProcs(ctx context.Context, requested int, diskDir string) int {
	if requested <= 0 {
		requested = runtime.GOMAXPROCS(0)
	}
	if requested <= 1 || testing.Testing() {
		return max(1, requested)
	}
	return resources.BuildParallelism(requested, resources.ReadHostState(ctx, diskDir), resources.DefaultThresholds())
}

// LocalBuildBackpressure checks whether a non-urgent local build in home should be deferred because a rollout build is running, an iOS/Xcode simulator test is running, or host pressure is severe.
func LocalBuildBackpressure(ctx context.Context, home string) error {
	if testing.Testing() {
		return nil
	}
	return assessLocalBuildBackpressure(
		home,
		func() (string, bool) { return resources.RunningSimulatorTest(ctx) },
		func() resources.HostState { return resources.ReadHostState(ctx, home) },
	)
}

func assessLocalBuildBackpressure(home string, simCheck func() (string, bool), hostCheck func() resources.HostState) error {
	if active, ok := ActiveRolloutInHome(home); ok {
		desc := "a rollout build is running"
		if active.Version != "" {
			desc = fmt.Sprintf("rollout build %s is running", active.Version)
		} else if len(active.Commit) >= 8 {
			desc = fmt.Sprintf("rollout build for %s is running", active.Commit[:8])
		}
		return DeferredError{Reason: fmt.Sprintf("%s (pid %d)", desc, active.PID), Wait: "wait for it to finish"}
	}
	if simCheck != nil {
		if reason, running := simCheck(); running {
			return DeferredError{Reason: reason, Wait: "wait for it to finish"}
		}
	}
	if hostCheck != nil {
		if p := resources.AssessPressure(hostCheck(), resources.DefaultThresholds()); p.Severe() {
			return DeferredError{Reason: p.Reason, Wait: "wait for load to drop"}
		}
	}
	return nil
}

func (l Store) checkBackpressure(ctx context.Context) error {
	if l.Force {
		return nil
	}
	if l.Backpressure != nil {
		return l.Backpressure(ctx)
	}
	if l.Root == "" {
		return nil
	}
	return LocalBuildBackpressure(ctx, filepath.Dir(l.Root))
}
