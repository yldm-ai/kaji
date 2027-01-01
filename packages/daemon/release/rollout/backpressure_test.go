//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
			roomErr = noRoomError{reason: "host memory pressure is severe (0.5 GB available of 16.0 GB)"}
			f.head = "c1"
			mu.Unlock()
			pause(time.Minute)

			st := state(t, dir)
			if st.Pending == nil || st.Pending.Commit != "c1" || !strings.Contains(st.Pending.WaitReason, "memory pressure is severe") {
				t.Fatalf("pending = %+v, want WaitReason for memory pressure", st.Pending)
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
		if !strings.Contains(allLogs, "c1 waits: host memory pressure is severe") {
			t.Errorf("missing memory wait log:\n%s", allLogs)
		}
		if !strings.Contains(allLogs, "c1 waits: host CPU pressure is severe") {
			t.Errorf("missing CPU wait log:\n%s", allLogs)
		}
		if !strings.Contains(allLogs, "c1 waits no longer") {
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

// A commit that waited for room when the nodes were asked again does not wait for a slow one of them as well once there is room, however busy the host is. After a try that failed under the load, and for what is merged later, the host needs headroom.
func TestABuildThatWaitedForRoomDoesNotWaitForASlowNode(t *testing.T) {
	for _, fails := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			f := &fixture{head: "c0", start: time.Now()}
			r := f.runner(t, dir)
			r.Quiet, r.Limit = 0, 0
			var full, asked atomic.Bool
			r.Room = func(_ context.Context, commit string) error {
				// A build that exists needs none.
				if commit == "c2" && full.Load() {
					return noRoomError{min: 12e9}
				}
				return nil
			}
			r.CanPrepare = func(context.Context) bool { return false }
			var tries atomic.Int32
			build := r.Build
			r.Build = func(ctx context.Context, commit string) (Build, error) {
				if commit == "c2" && tries.Add(1) == 1 && fails {
					return Build{}, retryableBuildError{reason: "a test timed out", loadSensitive: true}
				}
				return build(ctx, commit)
			}
			release := make(chan struct{})
			f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() {
				if full.Load() {
					asked.Store(true)
					<-release
				}
			}}}
			watchWith(t, r, func() {
				pause(time.Second)
				f.head = "c1"
				pause(time.Minute)
				full.Store(true)
				f.head = "c2"
				pause(10 * time.Minute)
				if !asked.Load() || tries.Load() != 0 {
					t.Fatalf("the node was asked: %t, builds of c2 without room: %d", asked.Load(), tries.Load())
				}
				full.Store(false)
				pause(5 * time.Minute)
				if tries.Load() != 1 {
					t.Errorf("c2 was built %d times beside the node, not once", tries.Load())
				}
				close(release)
				pause(5 * time.Minute)
				if st := state(t, dir); st.Rollout == nil || st.Rollout.Commit != "c2" || st.Rollout.Phase != PhaseDone || st.Pending != nil {
					t.Errorf("rollout %+v, pending %+v", st.Rollout, st.Pending)
				}
			})
		})
	}
}

func TestSourceBackpressureBlocksSevereHostPressure(t *testing.T) {
	dir := t.TempDir()
	okLoad := 2.0
	warnLoad := 18.0
	severeLoad := 45.0

	loadVal := okLoad
	s := Source{
		Dir:     dir,
		MinFree: 12e9,
		free:    func(string) (int64, error) { return 50e9, nil },
		hostState: func(context.Context) resources.HostState {
			v := loadVal
			return resources.HostState{Cores: 10, Load1: &v}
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

	// Severe load: blocks with plain reason and leaves the least that a build gets done with.
	loadVal = severeLoad
	err := s.Room(t.Context(), "abc12345")
	if !noRoom(err) || !strings.Contains(err.Error(), "CPU pressure is severe") {
		t.Fatalf("severe load Room = %v, want noRoomError with CPU pressure reason", err)
	}
	if got := s.effectiveProcs(t.Context(), 10); got != 2 {
		t.Fatalf("severe load effectiveProcs = %d, want 2", got)
	}
}

// A build uses no simulator, so one that somebody else works with does not hold it back, however long it runs.
func TestARolloutDoesNotWaitForASimulator(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("a process gets the name of a link only on Linux")
	}
	bin := t.TempDir()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	xcrun := filepath.Join(bin, "xcrun")
	// The shell runs the file simctl until its input ends, and looks like "xcrun simctl launch" meanwhile.
	if err := errors.Join(os.Symlink(sh, xcrun), os.WriteFile(filepath.Join(bin, "simctl"), []byte("read -r line\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(xcrun, "simctl", "launch", "booted", "dev.yldm.kaji.companion")
	cmd.Dir = bin
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	if _, running := resources.RunningSimulatorTest(t.Context()); !running {
		t.Fatal("the simulator workload is not seen")
	}

	load := 2.0
	var logged []string
	s := Source{Dir: t.TempDir(), MinFree: 12e9,
		free:      func(string) (int64, error) { return 50e9, nil },
		hostState: func(context.Context) resources.HostState { return resources.HostState{Cores: 10, Load1: &load} },
		Log:       func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) },
	}
	if err := s.Room(t.Context(), "abc12345"); err != nil {
		t.Fatalf("the watcher waits: %v", err)
	}
	if err := s.waitToBuild(t.Context(), "abc12345"); err != nil || len(logged) != 0 {
		t.Fatalf("the build waits: %v, logged %q", err, logged)
	}
	if !s.CanPrepare(t.Context()) {
		t.Error("the next build is not prepared beside a simulator")
	}
}

// A host that is never idle would hold the releases back for good. Builds give way to it for busyWait together, however many commits are merged meanwhile.
func TestABusyHostHoldsBuildsBackOnlySoLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		var (
			mu     sync.Mutex
			load   = 361.0
			free   = int64(50e9)
			logged []string
		)
		set := func(change func()) {
			mu.Lock()
			defer mu.Unlock()
			change()
		}
		note := func(format string, args ...any) {
			set(func() { logged = append(logged, fmt.Sprintf(format, args...)) })
		}
		s := Source{Dir: dir, MinFree: 12e9, Log: note,
			free: func(string) (int64, error) {
				mu.Lock()
				defer mu.Unlock()
				return free, nil
			},
			hostState: func(context.Context) resources.HostState {
				mu.Lock()
				defer mu.Unlock()
				load++ // no two looks find the same load
				v := load
				return resources.HostState{Cores: 10, Load1: &v}
			},
		}
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		watch := func(fn func()) {
			r := f.runner(t, dir)
			r.Quiet, r.Limit, r.Log, r.Room, r.CanPrepare = 0, 0, note, s.Room, s.CanPrepare
			build := r.Build
			r.Build = func(ctx context.Context, commit string) (Build, error) {
				if !slices.Contains(f.builds, commit) {
					if err := s.waitToBuild(ctx, commit); err != nil {
						return Build{}, err
					}
				}
				return build(ctx, commit)
			}
			watchWith(t, r, fn)
		}
		merge := func(commit string, d time.Duration) {
			handoff.Lock()
			f.head = commit
			handoff.Unlock()
			pause(d)
		}
		built := func(when, want string) {
			t.Helper()
			if got := fmt.Sprint(f.builds); got != want {
				mu.Lock()
				defer mu.Unlock()
				t.Fatalf("%s: built %s, want %s, logged %s", when, got, want, strings.Join(logged, "\n"))
			}
		}

		// Each merge comes before the last one waited long enough by itself, and the watch starts again in between.
		watch(func() {
			pause(time.Second)
			merge("c1", 4*time.Minute)
			merge("c2", 4*time.Minute)
			built("after 8 minutes", "[]")
			if st := state(t, dir); st.Pending == nil || st.Pending.Commit != "c2" || !strings.Contains(st.Pending.WaitReason, "CPU pressure is severe") {
				t.Fatalf("pending %+v", st.Pending)
			}
		})
		watch(func() {
			merge("c3", time.Minute)
			built("after 9 minutes", "[]")
			pause(2 * time.Minute)
			built("after 11 minutes", "[c3]")
		})
		set(func() {
			text := strings.Join(logged, "\n")
			if strings.Count(text, " waits: host CPU pressure is severe") != 2 || !strings.Contains(text, "c3 is built although the host is busy: builds waited 10m") {
				t.Fatalf("logged %s", text)
			}
			logged = nil
		})

		watch(func() {
			// The next build gives way anew. A disk that is full holds it back for as long as it takes.
			merge("c4", 8*time.Minute)
			built("c4 after 8 minutes", "[c3]")
			set(func() { free = 5e9 })
			pause(time.Hour)
			built("with a full disk", "[c3]")
			set(func() { free = 50e9 })
			pause(time.Minute)
			built("once the disk has room", "[c3 c4]")

			merge("c5", 9*time.Minute)
			built("c5 after 9 minutes", "[c3 c4]")
			pause(2 * time.Minute)
			built("c5 after 11 minutes", "[c3 c4 c5]")

			// An idle host ends the wait, and the next one begins anew.
			merge("c6", 5*time.Minute)
			set(func() { load = -1e6 })
			pause(time.Minute)
			built("on an idle host", "[c3 c4 c5 c6]")
			set(func() { load = 361 })
			merge("c7", 9*time.Minute)
			built("c7 after 9 minutes", "[c3 c4 c5 c6]")
		})
	})
}

// The disk can fill up between the look of the runner and the build. The watch goes on then, says what it waits for, and builds what is the newest commit once there is room.
func TestADiskThatFillsUpAsABuildBeginsDoesNotHoldTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		var full, freed atomic.Bool
		s := Source{Dir: dir, MinFree: 12e9, Log: t.Logf,
			free: func(string) (int64, error) {
				if full.Load() && !freed.Load() {
					return 5e9, nil
				}
				return 50e9, nil
			},
			hostState: func(context.Context) resources.HostState { return resources.HostState{} },
		}
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		r := f.runner(t, dir)
		r.Quiet, r.Limit, r.Room, r.CanPrepare = 0, 0, s.Room, s.CanPrepare
		build := r.Build
		r.Build = func(ctx context.Context, commit string) (Build, error) {
			if commit != "c0" {
				full.Store(true)
				if err := s.waitToBuild(ctx, commit); err != nil {
					return Build{}, err
				}
			}
			return build(ctx, commit)
		}
		watchWith(t, r, func() {
			pause(time.Second)
			handoff.Lock()
			f.head = "c1"
			handoff.Unlock()
			pause(20 * time.Minute)
			if st := state(t, dir); st.Pending == nil || st.Pending.Commit != "c1" || !strings.Contains(st.Pending.WaitReason, "12.0 GB free") {
				t.Errorf("after 20 minutes: pending %+v", st.Pending)
			}
			handoff.Lock()
			f.head = "c2"
			handoff.Unlock()
			pause(time.Minute)
			freed.Store(true)
			pause(5 * time.Minute)
			if got := fmt.Sprint(f.builds); got != "[c2]" {
				t.Errorf("built %s, want [c2]", got)
			}
		})
	})
}

// The tests of a check keep the host busy themselves, so a check that began does not wait for that.
func TestACheckDoesNotWaitForABusyHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		load := 400.0
		s := Source{Dir: t.TempDir(), MinFree: 12e9,
			free:      func(string) (int64, error) { return 50e9, nil },
			hostState: func(context.Context) resources.HostState { return resources.HostState{Cores: 10, Load1: &load} },
		}
		began := time.Now()
		if err := errors.Join(s.waitToCheck(t.Context(), "abc", t.TempDir()), s.waitForSpace(t.Context(), "abc")); err != nil || time.Since(began) != 0 {
			t.Fatalf("%v after %s", err, time.Since(began))
		}
	})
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

func TestRunnerRetriesLoadSensitiveBuildFailureWithBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit, r.Retry = 10*time.Second, 20*time.Second, time.Minute, time.Minute

		var (
			mu       sync.Mutex
			attempts int
			failFor  = 2
			logged   []string
		)
		build := r.Build
		r.Build = func(ctx context.Context, commit string) (Build, error) {
			mu.Lock()
			attempts++
			n := attempts
			limit := failFor
			mu.Unlock()
			if n <= limit {
				return Build{}, fmt.Errorf("check the commit: %w", retryableBuildError{
					reason:        "check github.com/yldm-ai/kaji/apps/cli failed under host pressure (host CPU pressure is severe (load 34.0 on 10 cores)): TestCLIRunOnTheLeastLoadedHost",
					cause:         errors.New("go test github.com/yldm-ai/kaji/apps/cli: --- FAIL: TestCLIRunOnTheLeastLoadedHost"),
					loadSensitive: true,
				})
			}
			return build(ctx, commit)
		}
		r.Log = func(format string, args ...any) {
			mu.Lock()
			logged = append(logged, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			// First attempt fails after Quiet (20s), schedules retry 1 in 1m.
			pause(35 * time.Second)

			st := state(t, dir)
			if st.Rollout == nil || st.Rollout.Phase != PhaseWaiting {
				t.Fatalf("after 1st load-sensitive failure: rollout = %+v, want PhaseWaiting", st.Rollout)
			}
			if st.Pending == nil || st.Pending.Commit != "c1" || st.Pending.Retries != 1 || st.Pending.RetryAt == nil {
				t.Fatalf("after 1st failure: pending = %+v, want retries=1 with RetryAt", st.Pending)
			}
			if !strings.Contains(st.Pending.WaitReason, "TestCLIRunOnTheLeastLoadedHost") || !strings.Contains(st.Pending.WaitReason, "retry 1 in 1m") {
				t.Fatalf("WaitReason = %q, want exact test name and retry backoff", st.Pending.WaitReason)
			}

			// During 1m backoff, no retry runs yet.
			pause(30 * time.Second)
			mu.Lock()
			gotAttempts := attempts
			mu.Unlock()
			if gotAttempts != 1 {
				t.Fatalf("retried too early during 1m backoff: attempts = %d", gotAttempts)
			}

			// After 1m backoff passes, 2nd attempt runs and fails, scheduling retry 2 in 2m.
			pause(45 * time.Second)
			st = state(t, dir)
			if st.Pending == nil || st.Pending.Retries != 2 || !strings.Contains(st.Pending.WaitReason, "retry 2 in 2m") {
				t.Fatalf("after 2nd failure: pending = %+v, want retries=2 with 2m backoff", st.Pending)
			}

			// After 2m backoff passes, 3rd attempt succeeds and completes rollout without needing another merge!
			pause(2*time.Minute + 20*time.Second)
			st = state(t, dir)
			if st.Pending != nil || st.Rollout == nil || st.Rollout.Commit != "c1" || st.Rollout.Phase != PhaseDone {
				t.Fatalf("after 3rd attempt recovery: state = %+v", st)
			}
		})

		mu.Lock()
		allLogs := strings.Join(logged, "\n")
		mu.Unlock()
		if !strings.Contains(allLogs, "failed transiently and will retry in 1m") || !strings.Contains(allLogs, "failed transiently and will retry in 2m") {
			t.Errorf("missing backoff retry logs:\n%s", allLogs)
		}
	})

	// A newer merge arriving during retry backoff coalesces cleanly and resets backoff.
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit, r.Retry = 10*time.Second, 20*time.Second, time.Minute, 5*time.Minute
		build := r.Build
		r.Build = func(ctx context.Context, commit string) (Build, error) {
			if commit == "c1" {
				return Build{}, retryableBuildError{
					reason:        "check apps/cli failed under host pressure",
					cause:         errors.New("go test apps/cli: timed out"),
					loadSensitive: true,
				}
			}
			return build(ctx, commit)
		}
		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			pause(35 * time.Second)
			st := state(t, dir)
			if st.Pending == nil || st.Pending.Retries != 1 || st.Pending.RetryAt == nil {
				t.Fatalf("expected c1 in backoff: %+v", st.Pending)
			}
			// Newer commit c2 arrives during the 5m backoff: resets retry backoff and rolls out after Quiet (20s).
			f.head = "c2"
			pause(45 * time.Second)
			st = state(t, dir)
			if st.Pending != nil || st.Rollout == nil || st.Rollout.Commit != "c2" || st.Rollout.Phase != PhaseDone {
				t.Fatalf("expected newer commit c2 to coalesce and succeed: %+v", st)
			}
		})
	})

	// Bounded non-load-sensitive check failure retries up to maxRetries then marks PhaseFailed.
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit, r.Retry = 10*time.Second, 20*time.Second, time.Minute, 30*time.Second
		var attempts atomic.Int32
		r.Build = func(context.Context, string) (Build, error) {
			attempts.Add(1)
			return Build{}, retryableBuildError{
				reason:     "check pkg/x failed: TestBroken",
				cause:      errors.New("go test pkg/x: FAIL TestBroken"),
				maxRetries: 2,
			}
		}
		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			// Attempt 1 -> 30s backoff -> attempt 2 -> 1m backoff -> attempt 3 -> PhaseFailed.
			pause(3 * time.Minute)
			st := state(t, dir)
			if got := attempts.Load(); got != 3 {
				t.Fatalf("attempts = %d, want 3 (1 initial + 2 retries)", got)
			}
			if st.Pending != nil || st.Rollout == nil || st.Rollout.Phase != PhaseFailed {
				t.Fatalf("after exhausting bounded retries: state = %+v", st)
			}
		})
	})
}

func TestCheckUnderHostPressureBacksOffAndReturnsRetryableError(t *testing.T) {
	oldBackoff, oldSettle := checkRetryBackoff, checkRetrySettleWait
	checkRetryBackoff, checkRetrySettleWait = 10*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { checkRetryBackoff, checkRetrySettleWait = oldBackoff, oldSettle })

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
	commit := write("packages/daemon/flaky/flaky_test.go", "package flaky\n\nimport \"testing\"\n\nfunc TestAlwaysFails(t *testing.T) { t.Fatal(\"boom under load\") }\n")

	warnLoad := 16.0
	var logged []string
	var logMu sync.Mutex
	s := Source{
		URL:    origin,
		Branch: "main",
		Dir:    filepath.Join(t.TempDir(), "rollouts"),
		hostState: func(context.Context) resources.HostState {
			v := warnLoad
			return resources.HostState{Cores: 10, Load1: &v}
		},
		Log: func(format string, args ...any) {
			logMu.Lock()
			logged = append(logged, fmt.Sprintf(format, args...))
			logMu.Unlock()
		},
	}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	err := s.Check(t.Context(), commit)
	if err == nil {
		t.Fatal("expected check error")
	}
	rerr, ok := asRetryableBuild(err)
	if !ok || !rerr.loadSensitive || rerr.maxRetries != 0 {
		t.Fatalf("expected loadSensitive retryableBuildError, got ok=%v rerr=%+v err=%v", ok, rerr, err)
	}
	if !strings.Contains(rerr.summary(), "host pressure") || !strings.Contains(rerr.summary(), "packages/daemon/flaky") {
		t.Fatalf("unexpected retryable summary: %q", rerr.summary())
	}
	logMu.Lock()
	allLogs := strings.Join(logged, "\n")
	logMu.Unlock()
	if !strings.Contains(allLogs, "waits before retrying failed checks") {
		t.Errorf("expected pressure settle backoff log, got:\n%s", allLogs)
	}
	// The wait may end with a newer commit, so the log names the failure before it.
	if before, _, _ := strings.Cut(allLogs, "waits before retrying failed checks"); !strings.Contains(before, "packages/daemon/flaky failed and are repeated") || !strings.Contains(before, "TestAlwaysFails") {
		t.Errorf("the failure is not logged before the wait:\n%s", allLogs)
	}
}

// A check that is nearly over ends although a newer commit is on the branch: a watch would begin again at every merge, and `kaji rollout now` would build the same commit without an end.
func TestACheckUnderHostPressureEndsAlthoughANewerCommitCame(t *testing.T) {
	oldBackoff, oldSettle := checkRetryBackoff, checkRetrySettleWait
	checkRetryBackoff, checkRetrySettleWait = 10*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { checkRetryBackoff, checkRetrySettleWait = oldBackoff, oldSettle })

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
	marker := filepath.Join(t.TempDir(), "failed-once")
	commit := write("packages/daemon/flaky/flaky_test.go", fmt.Sprintf("package flaky\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestFailsOnce(t *testing.T) {\n\tif _, err := os.Stat(%q); err != nil {\n\t\t_ = os.WriteFile(%q, nil, 0o600)\n\t\tt.Fatal(\"boom under load\")\n\t}\n}\n", marker, marker))
	write("newer.txt", "newer\n")

	load := 16.0
	s := Source{
		URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Log: t.Logf,
		hostState: func(context.Context) resources.HostState { return resources.HostState{Cores: 10, Load1: &load} },
	}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), commit); err != nil {
		t.Fatalf("the test passes when it is repeated, but the check says: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the test did not run")
	}
}

// A build that fails beside a slow rollout waits between its tries and has no more of them than one that runs alone. What it used up counts when the rollout is over.
func TestABuildThatFailsBesideARolloutBacksOff(t *testing.T) {
	for name, c := range map[string]struct {
		// slow is how long the node takes for c1, and failFor how many builds of c2 fail.
		slow    time.Duration
		failFor int32
		// beside and tries are how many builds of c2 began until the node was done and in all.
		beside, tries int32
		phase         string
	}{
		"a test that always fails":    {slow: time.Hour, failFor: 1000, beside: 3, tries: 3, phase: PhaseFailed},
		"it passes at last":           {slow: time.Hour, failFor: 2, beside: 3, tries: 3, phase: PhaseDone},
		"the node is done in between": {slow: 2 * time.Minute, failFor: 1000, beside: 1, tries: 3, phase: PhaseFailed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				f := &fixture{head: "c0", start: time.Now()}
				r := f.runner(t, dir)
				r.Quiet, r.Limit, r.Retry, r.Check = 0, 0, 4*time.Minute, 24*time.Hour
				var tries, beside atomic.Int32
				build := r.Build
				r.Build = func(ctx context.Context, commit string) (Build, error) {
					if commit == "c2" && tries.Add(1) <= c.failFor {
						return Build{}, retryableBuildError{reason: "check pkg/x failed: TestBroken", maxRetries: 2}
					}
					return build(ctx, commit)
				}
				f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() {
					if tries.Load() == 0 {
						pause(c.slow)
						beside.Store(tries.Load())
					}
				}}}
				watchWith(t, r, func() {
					pause(time.Second)
					f.head = "c1"
					pause(30 * time.Second)
					f.head = "c2"
					pause(2 * time.Hour)
				})
				if beside.Load() != c.beside || tries.Load() != c.tries {
					t.Errorf("c2 was built %d times beside the rollout and %d in all, want %d and %d", beside.Load(), tries.Load(), c.beside, c.tries)
				}
				if st := state(t, dir); st.Pending != nil || st.Rollout.Commit != "c2" || st.Rollout.Phase != c.phase {
					t.Errorf("rollout %+v, pending %+v, want %s", st.Rollout, st.Pending, c.phase)
				}
			})
		})
	}
}

// A watch goes on in a newer build right after a rollout. What the tries beside it used up is in the state by then.
func TestTriesBesideARolloutOutliveTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		var tries atomic.Int32
		f := &fixture{head: "c0", start: time.Now()}
		f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() { pause(2 * time.Minute) }}}
		watch := func(fn func()) {
			r := f.runner(t, dir)
			r.Quiet, r.Limit, r.Retry, r.Check = 0, 0, 4*time.Minute, 24*time.Hour
			build := r.Build
			r.Build = func(ctx context.Context, commit string) (Build, error) {
				if commit == "c2" {
					tries.Add(1)
					return Build{}, retryableBuildError{reason: "check pkg/x failed: TestBroken", maxRetries: 2}
				}
				return build(ctx, commit)
			}
			watchWith(t, r, fn)
		}
		watch(func() {
			pause(time.Second)
			f.head = "c1"
			pause(30 * time.Second)
			f.head = "c2"
			// It ends right after the node, before it looks at the branch again.
			pause(99*time.Second + 500*time.Millisecond)
		})
		if p := state(t, dir).Pending; p == nil || p.Commit != "c2" || p.Retries != 1 || p.RetryAt == nil {
			t.Fatalf("the watch left %+v", p)
		}
		watch(func() { pause(time.Hour) })
		if st := state(t, dir); tries.Load() != 3 || st.Rollout.Commit != "c2" || st.Rollout.Phase != PhaseFailed {
			t.Errorf("c2 was built %d times, want 3; rollout %+v", tries.Load(), st.Rollout)
		}
	})
}

// A build that is gone is made again for the nodes that still wait. That it fails once for the load of the host does not cost them the build.
func TestARebuildThatFailsUnderLoadKeepsTheRollout(t *testing.T) {
	for name, c := range map[string]struct {
		err     error
		failFor int32
		builds  int32
		phase   string
	}{
		"load":                     {retryableBuildError{reason: "killed", loadSensitive: true}, 2, 4, PhaseDone},
		"a test that always fails": {retryableBuildError{reason: "TestBroken", maxRetries: 2}, 1000, 4, PhaseFailed},
		"it does not compile":      {errors.New("does not compile"), 1000, 2, PhaseFailed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				node := &fakeNode{id: "a", results: []Result{{Outcome: Waiting, Detail: "busy"}, {Outcome: Rolled}}}
				f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
				r := f.runner(t, dir)
				r.Quiet, r.Limit, r.Check = 0, 0, 24*time.Hour
				var builds atomic.Int32
				build := r.Build
				r.Build = func(ctx context.Context, commit string) (Build, error) {
					// The first build is for the rollout itself.
					if n := builds.Add(1); n > 1 && n <= 1+c.failFor {
						return Build{}, c.err
					}
					return build(ctx, commit)
				}
				watchWith(t, r, func() {
					pause(time.Second)
					f.head = "c1"
					pause(time.Hour)
				})
				ro := state(t, dir).Rollout
				if ro.Phase != c.phase || builds.Load() != c.builds || (ro.Error == "") != (c.phase == PhaseDone) {
					t.Errorf("rollout %+v after %d builds, want %s after %d", ro, builds.Load(), c.phase, c.builds)
				}
			})
		})
	}
}
