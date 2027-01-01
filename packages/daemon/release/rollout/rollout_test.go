//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeNode answers with the next of its results, and then with the last one again.
type fakeNode struct {
	id      string
	results []Result
	calls   []string
	// watched says for each call whether the node was to watch a build that it runs already.
	watched []bool
}

func (n *fakeNode) ID() string   { return n.id }
func (n *fakeNode) Name() string { return n.id }
func (n *fakeNode) Roll(_ context.Context, b Build, retry, watch bool) Result {
	n.watched = append(n.watched, watch)
	call := b.Commit
	if retry {
		call += " new"
	}
	n.calls = append(n.calls, call)
	r := n.results[0]
	if len(n.results) > 1 {
		n.results = n.results[1:]
	}
	return r
}

type fixture struct {
	head   string
	builds []string
	nodes  []Node
	// errors of the functions
	headErr, fetchErr, buildErr error
	start                       time.Time
	builtAt                     []time.Duration
}

func (f *fixture) runner(t *testing.T, dir string) *Runner {
	return &Runner{
		Dir: dir,
		Head: func(context.Context) (string, error) {
			// Each look at the branch starts here, after what the test changed before its pause.
			handoff.Lock()
			defer handoff.Unlock()
			return f.head, f.headErr
		},
		Fetch: func(context.Context) error { return f.fetchErr },
		Build: func(_ context.Context, commit string) (Build, error) {
			if f.buildErr != nil {
				return Build{}, f.buildErr
			}
			if !slices.Contains(f.builds, commit) {
				f.builds, f.builtAt = append(f.builds, commit), append(f.builtAt, time.Since(f.start))
			}
			return Build{Commit: commit, Version: "v-" + commit}, nil
		},
		Nodes: func(context.Context) ([]Node, error) { return f.nodes, nil },
		Log:   t.Logf, Accept: accepted,
		Poll: 10 * time.Second, Quiet: 2 * time.Minute, Limit: 10 * time.Minute, Retry: time.Minute, Check: 5 * time.Minute,
	}
}

// watch runs fn beside a watch in dir and stops the watch after it.
func (f *fixture) watch(t *testing.T, dir string, fn func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.runner(t, dir).Watch(ctx) }()
	fn()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// accepted passes every canary.
func accepted(_ context.Context, b Build, note func(Acceptance)) Acceptance {
	a := Acceptance{Version: b.Version}
	for _, name := range AcceptanceChecks {
		a.Checks = append(a.Checks, Check{Name: name, Passed: true})
	}
	note(a)
	return a
}

func state(t *testing.T, dir string) State {
	t.Helper()
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func rolled() *fakeNode {
	return &fakeNode{id: "a", results: []Result{{Outcome: Rolled, From: "old", Version: "new"}, {Outcome: Current, Version: "new"}}}
}

type parallelNode struct {
	id     string
	active *atomic.Int32
	max    *atomic.Int32
	gate   <-chan struct{}
}

func (n *parallelNode) ID() string   { return n.id }
func (n *parallelNode) Name() string { return n.id }
func (n *parallelNode) Roll(ctx context.Context, b Build, _, _ bool) Result {
	active := n.active.Add(1)
	for {
		max := n.max.Load()
		if active <= max || n.max.CompareAndSwap(max, active) {
			break
		}
	}
	defer n.active.Add(-1)
	select {
	case <-n.gate:
	case <-ctx.Done():
		return Result{Outcome: Waiting}
	}
	return Result{Outcome: Rolled, Version: b.Version}
}

// slowNode runs roll before it answers.
type slowNode struct {
	fakeNode
	roll func()
}

func (n *slowNode) Roll(_ context.Context, b Build, _, _ bool) Result {
	n.roll()
	return Result{Outcome: Rolled, Version: b.Version}
}

// What is merged during a rollout is built beside it. The rollout after it waits for that build and does not start another one in the same directory.
func TestTheNextBuildRunsBesideARollout(t *testing.T) {
	for _, fails := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			f := &fixture{head: "c0"}
			f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() { pause(5 * time.Minute) }}}
			r := f.runner(t, dir)
			var building, both atomic.Int32
			var builds []string
			r.Build = func(_ context.Context, commit string) (Build, error) {
				if building.Add(1) > 1 {
					both.Add(1)
				}
				defer building.Add(-1)
				builds = append(builds, commit)
				if commit == "c2" {
					// It is not done when the nodes have c1.
					pause(6 * time.Minute)
					if fails {
						return Build{}, errors.New("does not compile")
					}
				}
				return Build{Commit: commit, Version: "v-" + commit}, nil
			}
			r.Check = 24 * time.Hour
			watchWith(t, r, func() {
				pause(time.Second)
				f.head = "c1"
				pause(2*time.Minute + 30*time.Second)
				f.head = "c2"
				pause(time.Hour)
			})
			if fmt.Sprint(builds) != "[c1 c2]" || both.Load() != 0 {
				t.Fatalf("built %v, %d at the same time", builds, both.Load())
			}
			ro, want := state(t, dir).Rollout, PhaseDone
			if fails {
				want = PhaseFailed
			}
			if ro.Commit != "c2" || ro.Phase != want {
				t.Fatalf("rollout %+v", ro)
			}
		})
	}
}

func TestPreparedBuildFinishesAfterWatchStopsAndStopsWithRunner(t *testing.T) {
	t.Run("finishes after watch stops", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{})
		release := make(chan struct{})
		r := &Runner{
			Poll:  time.Hour,
			Head:  func(context.Context) (string, error) { return "c1", nil },
			Fetch: func(context.Context) error { return nil },
			Build: func(buildCtx context.Context, commit string) (Build, error) {
				close(started)
				select {
				case <-release:
					return Build{Commit: commit, Version: "v-" + commit}, nil
				case <-buildCtx.Done():
					return Build{}, buildCtx.Err()
				}
			},
		}
		watch, stop := context.WithCancel(ctx)
		done := make(chan preparedNext, 1)
		go func() { done <- r.buildNext(ctx, watch, "c0", nil) }()
		<-started
		stop()
		close(release)
		select {
		case res := <-done:
			if res.build == nil || res.build.commit != "c1" || res.build.err != nil {
				t.Fatalf("expected finished prepared build after watch stop, got %+v", res)
			}
		case <-time.After(time.Second):
			t.Fatal("prepared build did not finish after release")
		}
	})

	t.Run("stops when runner context cancels", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{})
		r := &Runner{
			Poll:  time.Hour,
			Head:  func(context.Context) (string, error) { return "c1", nil },
			Fetch: func(context.Context) error { return nil },
			Build: func(buildCtx context.Context, _ string) (Build, error) {
				close(started)
				<-buildCtx.Done()
				return Build{}, buildCtx.Err()
			},
		}
		watch, stop := context.WithCancel(ctx)
		defer stop()
		done := make(chan preparedNext, 1)
		go func() { done <- r.buildNext(ctx, watch, "c0", nil) }()
		<-started
		cancel()
		select {
		case res := <-done:
			if res.build != nil {
				t.Fatalf("expected no prepared build after runner cancel, got %+v", res.build)
			}
		case <-time.After(time.Second):
			t.Fatal("prepared build did not stop with runner context")
		}
	})
}

// A build that is done when something newer is merged has passed minutes of checks. It goes out first, and the newer commit is built beside that.
func TestAPreparedBuildGoesOutBeforeANewerCommit(t *testing.T) {
	for name, c := range map[string]struct {
		buildErr error
		setBack  bool
		// restart ends the watch while the nodes get c1 and c2 is done, and starts another one.
		restart bool
		want    string
	}{
		"it passed":                  {want: "[c1 c2 c3]"},
		"it did not pass":            {buildErr: errors.New("does not compile"), want: "[c1 c3]"},
		"the branch lost its commit": {setBack: true, want: "[c1 c3]"},
		"another watch goes on":      {restart: true, want: "[c1 c2 c3]"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				f := &fixture{head: "c0", start: time.Now()}
				r := f.runner(t, dir)
				r.Check = 24 * time.Hour
				r.Before = func(_ context.Context, older, newer string) (bool, error) {
					return older < newer && !(c.setBack && older == "c2"), nil
				}
				var rolled, builds []string
				var rolledAt []time.Duration
				f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() {
					rolled, rolledAt = append(rolled, state(t, dir).Rollout.Commit), append(rolledAt, time.Since(f.start))
					pause(5 * time.Minute)
				}}}
				r.Build = func(_ context.Context, commit string) (Build, error) {
					if slices.Contains(builds, commit) {
						// A build that is done stays on the disk.
						return Build{Commit: commit, Version: "v-" + commit}, nil
					}
					builds = append(builds, commit)
					pause(2 * time.Minute)
					if commit == "c2" && c.buildErr != nil {
						return Build{}, c.buildErr
					}
					return Build{Commit: commit, Version: "v-" + commit}, nil
				}
				watchWith(t, r, func() {
					pause(time.Second)
					f.head = "c1"
					// Its nodes get it after 2 minutes of quiet and 2 of the build.
					pause(4*time.Minute + 30*time.Second)
					f.head = "c2"
					// It is due after 2 minutes and builds for 2 more.
					pause(3 * time.Minute)
					f.head = "c3"
					if c.restart {
						pause(time.Minute + 30*time.Second)
						return
					}
					pause(30 * time.Minute)
				})
				if c.restart {
					if st := state(t, dir); st.Prepared != "c2" {
						t.Fatalf("the state has the prepared commit %q", st.Prepared)
					}
					next := f.runner(t, dir)
					next.Check, next.Before, next.Build = r.Check, r.Before, r.Build
					watchWith(t, next, func() { pause(30 * time.Minute) })
				}
				if fmt.Sprint(rolled) != c.want || fmt.Sprint(builds) != "[c1 c2 c3]" {
					t.Fatalf("rolled %v at %v, built %v", rolled, rolledAt, builds)
				}
				if len(rolled) == 3 && rolledAt[2]-rolledAt[1] > 5*time.Minute+30*time.Second {
					t.Errorf("c3 was not built beside the rollout of c2: %v", rolledAt)
				}
				if st := state(t, dir); st.Prepared != "" || st.Pending != nil || st.Rollout.Commit != "c3" || st.Rollout.Phase != PhaseDone || st.Live != "c3" {
					t.Errorf("rollout %+v, pending %+v, live %s", st.Rollout, st.Pending, st.Live)
				}
			})
		})
	}
}

func TestRollKeepsCanaryThenOffersRemainingNodes(t *testing.T) {
	canaryGate, batchGate := make(chan struct{}), make(chan struct{})
	var active, maximum atomic.Int32
	nodes := make([]Node, 9)
	nodes[0] = &parallelNode{id: "0", active: &active, max: &maximum, gate: canaryGate}
	for i := 1; i < len(nodes); i++ {
		nodes[i] = &parallelNode{id: fmt.Sprint(i), active: &active, max: &maximum, gate: batchGate}
	}
	f := &fixture{head: "c1", nodes: nodes}
	r := f.runner(t, t.TempDir())
	finished := make(chan Rollout, 1)
	go func() {
		ro, err := r.Now(t.Context())
		if err != nil {
			t.Errorf("Now: %v", err)
		}
		finished <- ro
	}()
	deadline := time.After(time.Second)
	for maximum.Load() < 1 {
		select {
		case <-deadline:
			t.Fatal("rollout did not offer the canary host first")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if got := active.Load(); got != 1 {
		t.Fatalf("active canary hosts = %d", got)
	}
	close(canaryGate)
	for maximum.Load() < int32(len(nodes)-1) {
		select {
		case <-deadline:
			t.Fatal("rollout did not offer the remaining hosts in one batch")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if got := active.Load(); got != int32(len(nodes)-1) {
		t.Fatalf("active batch hosts = %d, hosts = %d", got, len(nodes)-1)
	}
	close(batchGate)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("rollout did not finish")
	}
	if got := maximum.Load(); got != int32(len(nodes)-1) {
		t.Fatalf("maximum active batch nodes = %d, hosts = %d", got, len(nodes)-1)
	}
}

func TestFailedCanaryDoesNotReachBatch(t *testing.T) {
	canary := &fakeNode{id: "canary", results: []Result{{Outcome: Failed, Detail: "crashed"}}}
	other := &fakeNode{id: "other", results: []Result{{Outcome: Rolled, Version: "new"}}}
	f := &fixture{head: "c1", nodes: []Node{canary, other}}
	ro, err := f.runner(t, t.TempDir()).Now(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if ro.Phase != PhaseFailed || len(canary.calls) != 1 || len(other.calls) != 0 {
		t.Fatalf("rollout %+v, canary calls %v, other calls %v", ro, canary.calls, other.calls)
	}
}

// A node that is busy, takes no builds or runs something newer proves nothing, so the next one gets the build alone, and a build that is bad everywhere reaches no other.
func TestOnlyAProvenBuildReachesAllNodes(t *testing.T) {
	node := func(id string, results ...Result) *fakeNode { return &fakeNode{id: id, results: results} }
	busy, off, newer := node("busy", Result{Outcome: Waiting}), node("off", Result{Outcome: Skipped}), node("newer", Result{Outcome: Current, Version: "v-c9"})
	bad := node("bad", Result{Outcome: Failed, Detail: "crashed"})
	others := []*fakeNode{rolled(), rolled()}
	f := &fixture{head: "c1", nodes: []Node{busy, off, newer, bad, others[0], others[1]}}
	dir := t.TempDir()
	ro, err := f.runner(t, dir).Now(t.Context())
	if err != nil || ro.Phase != PhaseFailed || !strings.Contains(ro.Error, "bad: crashed") || len(ro.Nodes) != 4 {
		t.Fatalf("rollout %+v, %v", ro, err)
	}
	for _, n := range others {
		if len(n.calls) != 0 {
			t.Fatalf("a node got the bad build: %v", n.calls)
		}
	}

	// Nobody can prove the build: it waits, and says so once.
	f.nodes = []Node{busy, off, newer}
	r := f.runner(t, dir)
	var logged []string
	r.Log = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	if ro, err = r.Now(t.Context()); err != nil || ro.Phase != PhaseWaiting || ro.Trial != nil {
		t.Fatalf("rollout %+v, %v", ro, err)
	}
	for range 2 {
		if err := r.resume(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	unproven := slices.DeleteFunc(logged, func(line string) bool { return !strings.Contains(line, "no computer has run v-c1") })
	if len(unproven) != 1 {
		t.Fatalf("logged %q", logged)
	}
}

// interrupted is a node whose watch does not end before the service is stopped.
type interrupted struct {
	fakeNode
	stop context.CancelFunc
}

func (n *interrupted) Roll(ctx context.Context, b Build, retry, watch bool) Result {
	n.fakeNode.Roll(ctx, b, retry, watch)
	n.stop()
	return Result{Outcome: Failed, Detail: "context canceled"}
}

// A service that is stopped while it watches the first node goes on with it: that one is watched again and alone, although it runs the build already.
func TestRestartGoesOnWatchingTheFirstNode(t *testing.T) {
	dir := t.TempDir()
	busy := &fakeNode{id: "busy", results: []Result{{Outcome: Waiting}, {Outcome: Rolled, Version: "v-c1"}}}
	ctx, stop := context.WithCancel(t.Context())
	first := &interrupted{fakeNode: fakeNode{id: "first", results: []Result{{}}}, stop: stop}
	other := rolled()
	other.id = "other"
	f := &fixture{head: "c1", nodes: []Node{busy, first, other}}
	if _, err := f.runner(t, dir).Now(ctx); err == nil {
		t.Fatal("the service was not stopped")
	}
	if trial := state(t, dir).Rollout.Trial; trial == nil || *trial != (Trial{Node: "first", Version: "v-c1"}) {
		t.Fatalf("trial %+v", trial)
	}

	// Now it turns out to be bad.
	bad := &fakeNode{id: "first", results: []Result{{Outcome: Failed, Detail: "crashed"}}}
	f.nodes = []Node{busy, bad, other}
	resume := func() Rollout {
		t.Helper()
		r := f.runner(t, dir)
		r.state = state(t, dir)
		if err := r.resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		return *state(t, dir).Rollout
	}
	saved, err := os.ReadFile(statePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if ro := resume(); ro.Phase != PhaseFailed || fmt.Sprint(bad.watched) != "[true]" || len(busy.calls) != 1 || len(other.calls) != 0 {
		t.Fatalf("rollout %+v, first %v, busy %v, other %v", ro, bad.watched, busy.calls, other.calls)
	}

	// It is good, and nobody else is watched.
	if err := os.WriteFile(statePath(dir), saved, 0o600); err != nil {
		t.Fatal(err)
	}
	good := &fakeNode{id: "first", results: []Result{{Outcome: Current, Version: "v-c1"}}}
	f.nodes = []Node{busy, good, other}
	if ro := resume(); ro.Phase != PhaseDone || ro.Trial == nil || !ro.Trial.Passed || fmt.Sprint(good.watched, other.watched) != "[true] [false]" {
		t.Fatalf("rollout %+v, first %v, other %v", ro, good.watched, other.watched)
	}
	// The next look at the nodes watches none again.
	if resume(); fmt.Sprint(good.watched) != "[true false]" {
		t.Fatalf("first %v", good.watched)
	}

	// The state of a version that did not keep the trial proves nothing.
	st := state(t, dir)
	st.Rollout.Trial, st.Rollout.Phase = nil, PhaseRolling
	if err := devrelease.WriteJSON(statePath(dir), st); err != nil {
		t.Fatal(err)
	}
	if resume(); fmt.Sprint(good.watched) != "[true false false]" || fmt.Sprint(busy.watched[len(busy.watched)-1]) != "true" {
		t.Fatalf("first %v, busy %v", good.watched, busy.watched)
	}
}

func TestWatchWaitsUntilMergesPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
		f.watch(t, dir, func() {
			pause(time.Hour)
			if len(f.builds) != 0 {
				t.Fatalf("built %v although nothing was merged", f.builds)
			}
			for _, c := range []string{"c1", "c2", "c3"} {
				f.head = c
				pause(time.Minute)
			}
			pause(3 * time.Minute)
		})
		if fmt.Sprint(f.builds) != "[c3]" {
			t.Fatalf("built %v", f.builds)
		}
		if ro := state(t, dir).Rollout; ro.Phase != PhaseDone || ro.Nodes[0].Outcome != Rolled || ro.FinishedAt == nil {
			t.Fatalf("rollout %+v", ro)
		}
	})
}

func TestWatchDoesNotWaitForeverWhileMergesKeepComing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		f.watch(t, t.TempDir(), func() {
			pause(time.Second)
			for i := range 11 {
				f.head = fmt.Sprintf("m%d", i)
				pause(time.Minute)
			}
		})
		if len(f.builds) != 1 || f.builtAt[0] < 10*time.Minute || f.builtAt[0] > 11*time.Minute {
			t.Fatalf("built %v at %v", f.builds, f.builtAt)
		}
	})
}

func TestWatchDefaultsCoalesceRapidMerges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit = DefaultPoll, DefaultQuiet, DefaultLimit
		var logs []string
		r.Log = func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		}
		watchWith(t, r, func() {
			pause(time.Second)
			// Rapid burst of 4 merges 15 seconds apart must coalesce into a single build.
			for i := range 4 {
				f.head = fmt.Sprintf("b%d", i)
				pause(15 * time.Second)
			}
			pause(2 * time.Minute)
		})
		if len(f.builds) != 1 || f.builds[0] != "b3" {
			t.Fatalf("expected burst to coalesce into one build of b3, built %v at %v", f.builds, f.builtAt)
		}
		if !strings.Contains(strings.Join(logs, "\n"), "waiting for more") {
			t.Fatalf("expected coalescing log, got %q", logs)
		}
	})

	// Explicit zero quiet period still rolls out immediately without waiting.
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0", nodes: []Node{rolled()}, start: time.Now()}
		r := f.runner(t, dir)
		r.Poll, r.Quiet, r.Limit = DefaultPoll, 0, DefaultLimit
		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "m1"
			pause(DefaultPoll + time.Second)
		})
		if len(f.builds) != 1 || f.builds[0] != "m1" || f.builtAt[0] > DefaultPoll+time.Second {
			t.Fatalf("explicit quiet=0 built %v at %v", f.builds, f.builtAt)
		}
	})
}

func TestWatchDoesNotDoubleWaitForPreparedBuildOrResetCapAfterRoll(t *testing.T) {
	t.Run("prepared build rolls out without a second quiet wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			f := &fixture{head: "c0", start: time.Now()}
			r := f.runner(t, dir)
			r.Check = 24 * time.Hour
			var rolled []string
			var rolledAt []time.Duration
			f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() {
				rolled = append(rolled, state(t, dir).Rollout.Commit)
				rolledAt = append(rolledAt, time.Since(f.start))
				pause(5 * time.Minute)
			}}}
			watchWith(t, r, func() {
				pause(time.Second)
				f.head = "c1"
				pause(2*time.Minute + 30*time.Second)
				f.head = "c2"
				// c1 started rolling around 2m10s and finishes at 7m10s. c2 is built during c1's roll and should start rolling right after 7m10s without waiting another 2m quiet period.
				pause(6 * time.Minute)
			})
			if fmt.Sprint(rolled) != "[c1 c2]" {
				t.Fatalf("rolled %v at %v", rolled, rolledAt)
			}
			if gap := rolledAt[1] - rolledAt[0]; gap > 5*time.Minute+30*time.Second {
				t.Fatalf("prepared build waited extra debounce: c1 at %v, c2 at %v (gap %v)", rolledAt[0], rolledAt[1], gap)
			}
		})
	})

	t.Run("continuous merges during roll keep their original max-wait clock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			f := &fixture{head: "c0", start: time.Now()}
			f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() { pause(3 * time.Minute) }}}
			r := f.runner(t, dir)
			r.Quiet = 2 * time.Minute
			r.Limit = 4 * time.Minute
			r.Check = 24 * time.Hour
			watchWith(t, r, func() {
				pause(time.Second)
				f.head = "c1"
				// Wait for c1 to start rolling (~2m10s).
				pause(2*time.Minute + 20*time.Second)
				// Keep merging every minute during c1's 3m roll and after it finishes;
				// the first post-c1 merge arrives at ~2m21s, so with Limit=4m the second build must start by ~6m30s, not ~9m10s.
				for i := range 5 {
					f.head = fmt.Sprintf("m%d", i)
					pause(time.Minute)
				}
			})
			if len(f.builds) < 2 {
				t.Fatalf("expected second build within max-wait cap, built %v at %v", f.builds, f.builtAt)
			}
			if f.builtAt[1] > 7*time.Minute {
				t.Fatalf("max-wait cap reset after roll finished: built %v at %v", f.builds, f.builtAt)
			}
		})
	})
}

func TestWatchPicksUpWhatWasMergedWhileItWasDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		f := &fixture{head: "c0", nodes: []Node{rolled()}}
		f.watch(t, dir, func() { pause(time.Minute) })
		f.head = "c1"
		// It stops again while c1 waits, and the commit is not forgotten.
		f.watch(t, dir, func() { pause(time.Minute) })
		if p := state(t, dir).Pending; p == nil || p.Commit != "c1" || len(f.builds) != 0 {
			t.Fatalf("pending %+v, built %v", p, f.builds)
		}
		f.watch(t, dir, func() { pause(3 * time.Minute) })
		if fmt.Sprint(f.builds) != "[c1]" {
			t.Fatalf("built %v", f.builds)
		}
	})
}

func TestFailedNodeStopsTheRollout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		bad := &fakeNode{id: "bad", results: []Result{{Outcome: Failed, Detail: "crashed"}, {Outcome: Rolled}, {Outcome: Current}}}
		last := rolled()
		f := &fixture{head: "c0", nodes: []Node{bad, last}}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
			if ro := state(t, dir).Rollout; ro.Phase != PhaseFailed || !strings.Contains(ro.Error, "bad: crashed") || len(bad.calls) != 1 || len(last.calls) != 0 {
				t.Fatalf("rollout %+v, calls %v %v", ro, bad.calls, last.calls)
			}
			// It is tried again only on request.
			if err := Request(dir); err != nil {
				t.Fatal(err)
			}
			pause(time.Minute)
		})
		if ro := state(t, dir).Rollout; ro.Phase != PhaseDone || bad.calls[1] != "c1 new" || len(last.calls) != 1 {
			t.Fatalf("rollout %+v, calls %v %v", ro, bad.calls, last.calls)
		}
	})
}

func TestBusyNodeIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		busy := &fakeNode{id: "busy", results: []Result{{Outcome: Waiting}, {Outcome: Waiting}, {Outcome: Rolled}, {Outcome: Current}}}
		other := rolled()
		other.id = "other"
		f := &fixture{head: "c0", nodes: []Node{busy, other}}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(2*time.Minute + 30*time.Second)
			if ro := state(t, dir).Rollout; ro.Phase != PhaseWaiting || ro.Nodes[1].Outcome != Rolled {
				t.Fatalf("rollout %+v", ro)
			}
			pause(3 * time.Minute)
		})
		if ro := state(t, dir).Rollout; ro.Phase != PhaseDone || ro.Nodes[0].Outcome != Rolled || ro.Nodes[1].Outcome != Rolled {
			t.Fatalf("rollout %+v", ro)
		}
		// The answer to the first try may have got lost, so only that one is new to the node.
		if fmt.Sprint(busy.calls[:3]) != "[c1 new c1 c1]" {
			t.Fatalf("calls %q", busy.calls)
		}
	})
}

// While the disk is short, a host still gets the build that is there already, and the next one is of the newest commit.
func TestAShortDiskHoldsOnlyTheNextBuildBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		busy := &fakeNode{id: "busy", results: []Result{{Outcome: Waiting}}}
		other := rolled()
		other.id = "other"
		f := &fixture{head: "c0", nodes: []Node{busy, other}, start: time.Now()}
		short, logged := false, []string{}
		room := func(_ context.Context, commit string) error {
			handoff.Lock()
			defer handoff.Unlock()
			if short && !slices.Contains(f.builds, commit) {
				return errors.New("no room")
			}
			return nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		r := f.runner(t, dir)
		r.Room = room
		r.Log = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
		build := r.Build
		r.Build = func(ctx context.Context, commit string) (Build, error) {
			// A Source waits here.
			for room(ctx, commit) != nil {
				select {
				case <-ctx.Done():
					return Build{}, ctx.Err()
				case <-time.After(spacePoll):
				}
			}
			return build(ctx, commit)
		}
		done := make(chan error, 1)
		go func() { done <- r.Watch(ctx) }()
		set := func(head string, full bool, d time.Duration) {
			handoff.Lock()
			f.head, short = head, full
			handoff.Unlock()
			pause(d)
		}
		set("c0", false, time.Second)
		set("c1", false, 3*time.Minute)
		if ro := state(t, dir).Rollout; ro.Phase != PhaseWaiting || ro.Commit != "c1" {
			t.Fatalf("rollout %+v", ro)
		}
		set("c2", true, 10*time.Minute)
		busy.results = []Result{{Outcome: Rolled, Version: "v-c1"}, {Outcome: Current, Version: "v-c1"}}
		pause(3 * time.Minute)
		if st := state(t, dir); st.Rollout.Commit != "c1" || st.Rollout.Phase != PhaseDone || st.Pending == nil || st.Pending.Commit != "c2" {
			t.Errorf("the busy host did not get the build that is there: %+v, pending %+v", st.Rollout, st.Pending)
		}
		// Somebody asks for the newest commit, which is noticed although it cannot be built yet.
		set("c3", true, time.Minute)
		if err := Request(dir); err != nil {
			t.Fatal(err)
		}
		pause(time.Minute)
		if _, err := os.Stat(requestPath(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the request was not noticed: %v", err)
		}
		set("c3", false, time.Minute)
		if st := state(t, dir); fmt.Sprint(f.builds) != "[c1 c3]" || st.Rollout.Commit != "c3" || st.Rollout.Phase != PhaseDone || st.Pending != nil {
			t.Errorf("built %v, rollout %+v, pending %+v", f.builds, st.Rollout, st.Pending)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if text := strings.Join(logged, "\n"); strings.Count(text, " waits: no room") != 1 || strings.Count(text, "c3 waits no longer") != 1 {
			t.Errorf("logged %s", text)
		}
	})
}

// A check that found no room is no failure of its commit: the watch comes back to it, or goes on with a newer one.
func TestACheckWithoutRoomKeepsTheCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}}
		full, tried := true, []string{}
		ctx, cancel := context.WithCancel(t.Context())
		r := f.runner(t, dir)
		build := r.Build
		r.Build = func(ctx context.Context, commit string) (Build, error) {
			handoff.Lock()
			none := full
			tried = append(tried, commit)
			handoff.Unlock()
			if none {
				return Build{}, fmt.Errorf("check the commit: %w", noRoomError{min: 12e9, cause: errOutdated})
			}
			return build(ctx, commit)
		}
		done := make(chan error, 1)
		go func() { done <- r.Watch(ctx) }()
		set := func(head string, short bool, d time.Duration) {
			handoff.Lock()
			f.head, full = head, short
			handoff.Unlock()
			pause(d)
		}
		set("c0", true, time.Second)
		set("c1", true, 3*time.Minute)
		if st := state(t, dir); st.Rollout == nil || st.Rollout.Phase != PhaseBuilding || st.Pending == nil || st.Pending.Commit != "c1" || !slices.Contains(tried, "c1") {
			t.Errorf("rollout %+v, pending %+v, tried %v", st.Rollout, st.Pending, tried)
		}
		set("c2", true, time.Second)
		set("c2", false, 5*time.Minute)
		if st := state(t, dir); fmt.Sprint(f.builds) != "[c2]" || st.Rollout.Commit != "c2" || st.Rollout.Phase != PhaseDone || st.Pending != nil {
			t.Errorf("built %v, rollout %+v, pending %+v", f.builds, st.Rollout, st.Pending)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})

	// A single rollout has no other occasion, so it stays with its commit.
	f := &fixture{head: "c1", nodes: []Node{rolled()}}
	r := f.runner(t, t.TempDir())
	build, tries := r.Build, 0
	r.Build = func(ctx context.Context, commit string) (Build, error) {
		if tries++; tries < 3 {
			return Build{}, noRoomError{min: 12e9}
		}
		return build(ctx, commit)
	}
	if ro, err := r.Now(t.Context()); err != nil || ro.Phase != PhaseDone || tries != 3 {
		t.Errorf("a single rollout: %+v, %v after %d tries", ro, err, tries)
	}
}

// A build whose upload failed reaches no host while the disk is short either.
func TestAShortDiskDoesNotPassOverTheUpload(t *testing.T) {
	dir, node := t.TempDir(), rolled()
	now := time.Now()
	f := &fixture{head: "c2", nodes: []Node{node}}
	r := f.runner(t, dir)
	r.Room = func(_ context.Context, commit string) error {
		if commit == "c2" {
			return errors.New("no room")
		}
		return nil
	}
	r.state = State{Head: "c2", Pending: &Pending{Commit: "c2", Since: now.Add(-time.Hour), Changed: now.Add(-time.Hour)}, Rollout: &Rollout{Commit: "c1", Phase: PhaseUploading}}
	if err := r.step(t.Context()); err != nil || len(node.calls) != 0 {
		t.Fatalf("%v, calls %v", err, node.calls)
	}
}

func TestFinishedRolloutIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		// The node crashes after the rollout and goes back by itself.
		node := &fakeNode{id: "a", results: []Result{{Outcome: Rolled}, {Outcome: Current}, {Outcome: Failed, Detail: "went back"}}}
		f := &fixture{head: "c0", nodes: []Node{node}}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(time.Hour)
		})
		if ro := state(t, dir).Rollout; ro.Phase != PhaseFailed || len(node.calls) != 3 {
			t.Fatalf("rollout %+v, calls %v", ro, node.calls)
		}
	})
}

func TestBuildAndFetchFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, fetchErr: errors.New("offline")}
		f.watch(t, dir, func() {
			pause(time.Second)
			f.head = "c1"
			pause(10 * time.Minute)
			if st := state(t, dir); st.Pending == nil || st.Rollout != nil {
				t.Fatalf("a commit that could not be fetched: %+v", st)
			}
			f.fetchErr, f.buildErr = nil, errors.New("does not compile")
			pause(time.Minute)
			if st := state(t, dir); st.Pending != nil || st.Rollout.Phase != PhaseFailed || len(node.calls) != 0 {
				t.Fatalf("a commit that does not compile: %+v, calls %v", st, node.calls)
			}
			f.head, f.buildErr = "c2", nil
			pause(3 * time.Minute)
		})
		if ro := state(t, dir).Rollout; ro.Commit != "c2" || ro.Phase != PhaseDone {
			t.Fatalf("rollout %+v", ro)
		}
	})
}

func TestNowRollsTheHeadOut(t *testing.T) {
	dir := t.TempDir()
	f := &fixture{head: "c0", nodes: []Node{rolled()}}
	ro, err := f.runner(t, dir).Now(t.Context())
	if err != nil || ro.Commit != "c0" || ro.Phase != PhaseDone {
		t.Fatalf("%+v, %v", ro, err)
	}
}

func TestLockAllowsOneRollout(t *testing.T) {
	dir := t.TempDir()
	lock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, config.ErrDaemonRunning) {
		t.Fatalf("second lock: %v", err)
	}
	lock.Release()
	if lock, err = Lock(dir); err != nil {
		t.Fatal(err)
	}
	lock.Release()
}

func TestNodesSkipHostsThatTakeNoBuild(t *testing.T) {
	nodes := Nodes([]protocol.ConnectedHost{
		{ID: "off", Name: "off", URL: "ssh://off", Disabled: true},
		{ID: "ws", Name: "ws", URL: "ws://192.0.2.1:6777"},
		{ID: "ok", Name: "ok", URL: "ssh://user@box:2222"},
	}, NodeOptions{})
	if len(nodes) != 4 || nodes[0].ID() != "local" {
		t.Fatalf("nodes %+v", nodes)
	}
	for _, n := range nodes[1:3] {
		if r := n.Roll(t.Context(), Build{}, true, true); r.Outcome != Skipped || r.Detail == "" {
			t.Errorf("%s: %+v", n.Name(), r)
		}
	}
	if n := nodes[3].(sshNode); n.skip != "" {
		t.Errorf("an SSH host is skipped: %s", n.skip)
	}
}

func TestResultSurvivesALoginBanner(t *testing.T) {
	want := Result{Outcome: Rolled, From: "1", Version: "2", Detail: "a \"b\"\nc"}
	got, err := ParseResult("Welcome!\r\n" + FormatResult(want) + "\r\nbye\n")
	if err != nil || got != want {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := ParseResult("Welcome!\n"); err == nil {
		t.Fatal("no result was accepted")
	}
}

func TestDeliveryProgressKeepsOnlyTheLastTransferPath(t *testing.T) {
	got := deliveryProgress("PROGRESS downloading directly\nPROGRESS downloading build via host proxy\n" + FormatResult(Result{Outcome: Rolled}))
	if got != "downloading build via host proxy" {
		t.Fatalf("progress %q", got)
	}
	if got := deliveryProgress(FormatResult(Result{Outcome: Rolled})); got != "" {
		t.Fatalf("progress on result-only output %q", got)
	}
}

// The detail quotes what programs print, such as a file name in an old encoding. The result has to arrive anyway.
func TestResultQuotesAnyEncoding(t *testing.T) {
	got, err := ParseResult(FormatResult(Result{Outcome: Failed, Version: "2", Detail: "tar: caf\xe9: not found"}))
	if want := (Result{Outcome: Failed, Version: "2", Detail: "tar: caf\ufffd: not found"}); err != nil || got != want {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestLoadStateRejectsADamagedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(statePath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(dir); err == nil {
		t.Fatal("a damaged state was accepted")
	}
}

// handoff tells the race detector that the watch reads the fixture after the test wrote it, which fake time alone does not.
var handoff sync.Mutex

// pause lets fake time pass and the watch finish what was due, so that the test can look at the fixture and change it.
func pause(d time.Duration) {
	handoff.Lock()
	handoff.Unlock() //nolint:staticcheck // only the order counts
	time.Sleep(d)
	synctest.Wait()
}

// testBuild is a build of commit whose binaries are shell scripts.
func testBuild(t *testing.T, commit string) Build {
	t.Helper()
	b := Build{Commit: commit, Version: "0.2.0.1-dev.1", Binaries: map[string]devrelease.PlatformBinary{}}
	dir := t.TempDir()
	for _, platform := range protocol.RolloutPlatforms {
		path := filepath.Join(dir, fileName(platform))
		content := "#!/bin/sh\necho \"" + commit[:12] + " " + platform + " $3\"\n"
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
		sum, err := devrelease.Digest(path)
		if err != nil {
			t.Fatal(err)
		}
		b.Binaries[platform] = devrelease.PlatformBinary{Path: path, SHA256: sum, Size: int64(len(content))}
	}
	return b
}

func commit(i int) string { return fmt.Sprintf("%012x%028x", 0xabc000+i, 0) }

// fakeTarget fails as long as err is set.
type fakeTarget struct {
	err     error
	uploads int
}

func (*fakeTarget) String() string { return "the shelf" }
func (f *fakeTarget) Upload(context.Context, Build) error {
	f.uploads++
	return f.err
}
func (*fakeTarget) Link(context.Context, Build, string) (string, error) { return "", nil }
func (*fakeTarget) Prune(context.Context, Build) error                  { return errors.New("no permission") }

// promoter is a target that counts promotions, and fails the first times.
type promoter struct {
	fakeTarget
	failures, calls int
}

func (p *promoter) Complete(_ context.Context, b Build) (Build, error) { return b, nil }

func (p *promoter) Promote(context.Context, Build) error {
	p.calls++
	if p.calls <= p.failures {
		return errors.New("offline")
	}
	return nil
}
