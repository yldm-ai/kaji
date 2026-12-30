//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
)

func TestRunnerSurfacesPlainWaitReasonAndSkipsPrepareUnderPressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit = 10*time.Second, 20*time.Second, time.Minute

		var (
			mu         sync.Mutex
			roomErr    error
			logged     []string
			canPrepare = false
		)
		r.Room = func(context.Context, string) error {
			mu.Lock()
			defer mu.Unlock()
			return roomErr
		}
		r.CanPrepare = func(context.Context) bool {
			mu.Lock()
			defer mu.Unlock()
			return canPrepare
		}
		r.Log = func(format string, args ...any) {
			mu.Lock()
			logged = append(logged, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		watchWith(t, r, func() {
			pause(time.Second)

			mu.Lock()
			roomErr = noRoomError{reason: "iOS simulator test (YldmKeyboardTestHost) is running"}
			f.head = "c1"
			mu.Unlock()
			pause(time.Minute)

			st := state(t, dir)
			if st.Pending == nil || st.Pending.Commit != "c1" || !strings.Contains(st.Pending.WaitReason, "YldmKeyboardTestHost") {
				t.Fatalf("pending = %+v, want WaitReason naming YldmKeyboardTestHost", st.Pending)
			}

			// Reason changes to CPU pressure: state and log update with the new plain reason.
			mu.Lock()
			roomErr = noRoomError{reason: "host CPU pressure is severe (load 45.0 on 10 cores)"}
			mu.Unlock()
			pause(30 * time.Second)

			st = state(t, dir)
			if st.Pending == nil || !strings.Contains(st.Pending.WaitReason, "CPU pressure is severe") {
				t.Fatalf("pending = %+v, want updated WaitReason for CPU pressure", st.Pending)
			}

			// Pressure clears: build proceeds and WaitReason clears.
			mu.Lock()
			roomErr = nil
			mu.Unlock()
			pause(time.Minute)

			st = state(t, dir)
			if st.Pending != nil || st.Rollout == nil || st.Rollout.Commit != "c1" || st.Rollout.Phase != PhaseDone {
				t.Fatalf("after clear: state = %+v", st)
			}
		})

		mu.Lock()
		allLogs := strings.Join(logged, "\n")
		mu.Unlock()
		if !strings.Contains(allLogs, "c1 waits: iOS simulator test (YldmKeyboardTestHost) is running") {
			t.Errorf("missing simulator wait log:\n%s", allLogs)
		}
		if !strings.Contains(allLogs, "c1 waits: host CPU pressure is severe") {
			t.Errorf("missing CPU wait log:\n%s", allLogs)
		}
		if !strings.Contains(allLogs, "has room for c1 again") {
			t.Errorf("missing recovery log:\n%s", allLogs)
		}
	})

	// Speculative prepareNext does not build when CanPrepare returns false (host pressure warning/severe).
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0", start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit = 10*time.Second, 20*time.Second, time.Minute
		var canPrepare atomic.Bool
		canPrepare.Store(false)
		r.CanPrepare = func(context.Context) bool { return canPrepare.Load() }

		rolling := make(chan struct{})
		releaseRoll := make(chan struct{})
		var once sync.Once
		f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() {
			once.Do(func() {
				close(rolling)
				<-releaseRoll
			})
		}}}

		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			<-rolling
			// Merge c2 while c1 is rolling and wait well past Quiet+Limit.
			f.head = "c2"
			pause(3 * time.Minute)
			if len(f.builds) != 1 {
				t.Fatalf("speculative build ran while CanPrepare=false: built %v", f.builds)
			}
			close(releaseRoll)
			pause(time.Minute)
			if len(f.builds) != 2 || f.builds[1] != "c2" {
				t.Fatalf("expected c2 to build after roll ended, built %v", f.builds)
			}
		})
	})
}

func TestSourceBackpressureBlocksSimulatorAndSevereHostPressure(t *testing.T) {
	dir := t.TempDir()
	okLoad := 2.0
	warnLoad := 18.0
	severeLoad := 45.0

	var (
		loadVal = okLoad
		simMsg  = ""
	)
	s := Source{
		Dir:     dir,
		MinFree: 12e9,
		free:    func(string) (int64, error) { return 50e9, nil },
		hostState: func(context.Context) resources.HostState {
			v := loadVal
			return resources.HostState{Cores: 10, Load1: &v}
		},
		simRunning: func(context.Context) (string, bool) {
			return simMsg, simMsg != ""
		},
	}

	if err := s.Room(t.Context(), "abc12345"); err != nil {
		t.Fatalf("healthy host blocked: %v", err)
	}
	if !s.CanPrepare(t.Context()) {
		t.Fatal("healthy host should allow CanPrepare")
	}
	if got := s.effectiveProcs(t.Context(), 10); got != 10 {
		t.Fatalf("idle effectiveProcs = %d, want 10", got)
	}

	// Warning load: still allowed to build, but capped parallelism and no speculative prepareNext.
	loadVal = warnLoad
	if err := s.Room(t.Context(), "abc12345"); err != nil {
		t.Fatalf("warning load should not block main rollout: %v", err)
	}
	if s.CanPrepare(t.Context()) {
		t.Fatal("warning load should disable speculative CanPrepare")
	}
	if got := s.effectiveProcs(t.Context(), 10); got > 3 {
		t.Fatalf("warning load effectiveProcs = %d, want <= 3", got)
	}

	// Severe load: blocks with plain reason and caps parallelism to 1.
	loadVal = severeLoad
	err := s.Room(t.Context(), "abc12345")
	if !noRoom(err) || !strings.Contains(err.Error(), "CPU pressure is severe") {
		t.Fatalf("severe load Room = %v, want noRoomError with CPU pressure reason", err)
	}
	if got := s.effectiveProcs(t.Context(), 10); got != 1 {
		t.Fatalf("severe load effectiveProcs = %d, want 1", got)
	}

	// Simulator test running: blocks even when CPU load is healthy.
	loadVal = okLoad
	simMsg = "iOS simulator test (YldmKeyboardTestHost) is running"
	err = s.Room(t.Context(), "abc12345")
	if !noRoom(err) || !strings.Contains(err.Error(), "YldmKeyboardTestHost") {
		t.Fatalf("simulator running Room = %v, want noRoomError naming YldmKeyboardTestHost", err)
	}
	if s.CanPrepare(t.Context()) {
		t.Fatal("running simulator test should disable CanPrepare")
	}
}

func TestCheckReusesPersistentCheckoutAcrossCommits(t *testing.T) {
	origin, run := newOrigin(t)
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(origin, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
		run("add", ".")
		run("commit", "--quiet", "-m", name)
		return run("rev-parse", "HEAD")
	}
	write("go.work", "go 1.27\n\nuse (\n\t./apps/cli\n\t./apps/kaji\n\t./packages/daemon\n)\n")
	write("packages/daemon/go.mod", "module github.com/yldm-ai/kaji/packages/daemon\n\ngo 1.27\n")
	c1 := write("packages/daemon/sample/sample_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n")

	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts")}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), c1); err != nil {
		t.Fatalf("first check: %v", err)
	}
	workGit := filepath.Join(s.Dir, "check-work", "source", ".git")
	info1, err := os.Stat(workGit)
	if err != nil {
		t.Fatalf("expected persistent check-work/source checkout: %v", err)
	}

	// Second commit reuses the same check-work/source checkout (same .git directory).
	c2 := write("packages/daemon/sample/sample_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) { t.Log(\"v2\") }\n")
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), c2); err != nil {
		t.Fatalf("second check: %v", err)
	}
	info2, err := os.Stat(workGit)
	if err != nil {
		t.Fatalf("persistent checkout missing after second check: %v", err)
	}
	if !os.SameFile(info1, info2) {
		t.Fatalf("expected second check to reuse persistent check-work/source .git dir")
	}

	// Verify temporary .check-* dirs were still cleaned up.
	if left, _ := filepath.Glob(filepath.Join(s.Dir, ".check-*")); len(left) != 0 {
		t.Fatalf("ephemeral .check-* left behind: %v", left)
	}
}
