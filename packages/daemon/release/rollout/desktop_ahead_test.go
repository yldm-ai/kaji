//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
)

// rollout writes what the rollout in the same directory does.
func (w *desktopWorld) rollout(commit, version, phase string) {
	w.t.Helper()
	st := State{Rollout: &Rollout{Commit: commit, Version: version, Phase: phase, StartedAt: time.Now()}}
	if err := errors.Join(os.MkdirAll(w.r.Dir, 0o700), devrelease.WriteJSON(statePath(w.r.Dir), st)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *desktopWorld) releasedAlready() bool {
	st, err := LoadState(w.r.Dir)
	return err == nil && st.Rollout != nil && st.Rollout.Phase == PhaseRolling
}

func (w *desktopWorld) building(commit string) (done func()) {
	w.t.Helper()
	done, err := devrelease.MarkRolloutBuild(w.r.Dir, devrelease.ActiveRollout{Commit: commit, Stage: "build"})
	if err != nil {
		w.t.Fatal(err)
	}
	return done
}

func TestTheDesktopAppIsTestedWhileItsDaemonIsBuilt(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	if got := w.r.candidate(); got != "" {
		t.Errorf("candidate %q without a rollout", got)
	}
	done := w.building(w.rel.Commit)
	if got := w.r.candidate(); got != w.rel.Commit {
		t.Errorf("candidate %q while %q is built", got, w.rel.Commit)
	}
	// The checks of the daemon end while the last part of the tests runs, and its version is known.
	w.onCall = func(call string) {
		if call == "test-clients.sh --own-home shared" {
			done()
			w.rollout(w.rel.Commit, w.rel.Version, PhaseUploading)
		}
	}
	if err := w.r.prepareApp(t.Context(), w.r.candidate()); err != nil {
		t.Fatal(err)
	}
	w.expect("tested ahead", w.ran("test-clients.sh --own-home"), "ade", "shared")
	w.expect("packed ahead", w.ran("build-client.sh"), "--check", "ade 0.2.0.8")
	w.expect("nothing is public before the release", w.ran("publish-client.sh"))
	w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
	if got := w.r.candidate(); got != w.rel.Commit {
		t.Errorf("candidate %q while %q is a canary", got, w.rel.Commit)
	}
	w.rollout(w.rel.Commit, w.rel.Version, PhaseRolling)
	if got := w.r.candidate(); got != "" {
		t.Errorf("candidate %q after the release", got)
	}

	// Another process goes on with the release, as after a restart.
	w.calls, w.onCall = nil, nil
	w.r = &DesktopRunner{Dir: w.r.Dir, URL: w.r.URL, Branch: w.r.Branch, Release: w.r.Release, Poll: w.r.Poll, Log: w.r.Log, Tell: w.r.Tell, latest: w.r.latest, run: w.r.run}
	w.step()
	w.expect("only the rest is tested", w.ran("test-clients.sh --own-home"), "others", "studio")
	w.expect("the app is not packed again", w.ran("build-client.sh"), "--check", "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8", "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
	if left, _ := os.ReadDir(packedPath(w.r.Dir)); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Only what was packed from the commit and as the version of the release goes out.
func TestAnotherPackedAppIsNotPublished(t *testing.T) {
	w := newDesktopWorld(t)
	w.due = nil
	w.rollout(w.rel.Commit, "0.2.0.7", PhaseCanary)
	if err := w.r.prepareApp(t.Context(), w.rel.Commit); err != nil {
		t.Fatal(err)
	}
	w.step()
	w.expect("built", w.ran("build-client.sh"), "--check", "ade 0.2.0.7", "--check", "ade 0.2.0.8")
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8")
}

// An app that did not get ready is packed by the release.
func TestAnAppThatFailsAheadIsPackedForTheRelease(t *testing.T) {
	w := newDesktopWorld(t)
	w.due = nil
	w.fail["build-client.sh ade 0.2.0.8"] = 1
	w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
	if err := w.r.prepareApp(t.Context(), w.rel.Commit); err == nil {
		t.Fatal("a failed build is no error")
	}
	w.step()
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8")
}

// The release waits for the app that is packed at that moment, and does not pack it twice.
func TestAReleaseWaitsForTheAppThatIsPacked(t *testing.T) {
	w := newDesktopWorld(t)
	w.due = nil
	w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
	packing, goOn, ready := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	w.r.run = func(ctx context.Context, tree, script string, env []string, args ...string) (string, error) {
		if script == "build-client.sh" && args[0] == desktopApp {
			close(packing)
			<-goOn
		}
		if script == "publish-client.sh" {
			if _, err := os.Stat(distPath(tree, desktopApp)); err != nil {
				t.Errorf("nothing to publish: %v", err)
			}
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.run(ctx, tree, script, env, args...)
	}
	go func() { ready <- w.r.prepareApp(t.Context(), w.rel.Commit) }()
	<-packing
	w.rollout(w.rel.Commit, w.rel.Version, PhaseRolling)
	time.AfterFunc(50*time.Millisecond, func() { close(goOn) })
	w.step()
	if err := <-ready; err != nil {
		t.Error(err)
	}
	w.expect("built once", w.ran("build-client.sh ade"), "0.2.0.8")
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8")
}

// The computer is busy with the daemon then, so a failure is no result.
func TestATestThatFailsAheadRunsAgainForTheRelease(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.due = nil
	w.fail["test-clients.sh --own-home ade"] = 1
	if err := w.r.prepareApp(t.Context(), w.rel.Commit); err == nil {
		t.Fatal("a failed test is no error")
	}
	w.calls = nil
	w.step()
	w.expect("tested", w.ran("test-clients.sh --own-home"), "ade", "shared")
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8")
}

func TestATestAheadEndsWithItsCommit(t *testing.T) {
	const other = "1111111111111111111111111111111111111111"
	for _, tc := range []struct {
		name    string
		then    func(w *desktopWorld)
		dropped bool
		packed  bool
	}{
		{"its checks failed", func(w *desktopWorld) { w.rollout(w.rel.Commit, "", PhaseFailed) }, true, false},
		{"another commit is built instead", func(w *desktopWorld) { w.building(other) }, true, false},
		{"it waits for another try", func(w *desktopWorld) { w.rollout(w.rel.Commit, "", PhaseWaiting) }, false, true},
		{"the next is built while it is rolled out", func(w *desktopWorld) {
			w.rollout(w.rel.Commit, w.rel.Version, PhaseRolling)
			w.building(other)
		}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newDesktopWorld(t)
			w.notOnGitHub()
			w.r.run = func(ctx context.Context, tree, script string, env []string, args ...string) (string, error) {
				out, err := w.run(ctx, tree, script, env, args...)
				if script == "test-clients.sh" && args[1] == desktopApp {
					tc.then(w)
					select {
					case <-ctx.Done():
						return "", ctx.Err()
					case <-time.After(100 * w.r.Poll):
					}
				}
				if script == "test-clients.sh" && args[1] == sharedPart && !w.releasedAlready() {
					w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
				}
				return out, err
			}
			err := w.r.prepareApp(t.Context(), w.rel.Commit)
			if tc.dropped != errors.Is(err, errDropped) || !tc.dropped && err != nil {
				t.Errorf("error %v", err)
			}
			if packed := len(w.ran("build-client.sh ade")) > 0; packed != tc.packed {
				t.Errorf("packed: %v", packed)
			}
			if w.r.passed(w.rel.Commit, desktopApp) == tc.dropped {
				t.Errorf("passed: %v", !tc.dropped)
			}
		})
	}
}

// The tests can take longer than the rollout of their commit. Nothing waits for its canary then, which would keep the clients of all later releases back once a renewal holds them.
func TestTestsThatOutlastTheirRolloutEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const next = "1111111111111111111111111111111111111111"
		w := newDesktopWorld(t)
		w.notOnGitHub()
		w.r.Poll = time.Minute
		w.onCall = func(call string) {
			switch call {
			case "test-clients.sh --own-home ade":
				w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
				time.Sleep(5 * time.Minute)
				w.rollout(w.rel.Commit, w.rel.Version, PhaseRolling)
				time.Sleep(5 * time.Minute)
			case "test-clients.sh --own-home shared":
				w.rollout(next, "", PhaseBuilding)
				w.building(next)
				time.Sleep(5 * time.Minute)
			}
		}
		ctx, stop := context.WithTimeout(t.Context(), 24*time.Hour)
		defer stop()
		if err := w.r.prepareApp(ctx, w.rel.Commit); err != nil {
			t.Errorf("error %v", err)
		}
		if !w.r.passed(w.rel.Commit, desktopApp) || !w.r.passed(w.rel.Commit, sharedPart) {
			t.Error("the release has to run the tests again")
		}
		w.expect("the release packs the app by itself", w.ran("build-client.sh"), "--check")
	})
}

// A watch that starts again during the canary, or goes on in a newer build, has the app that is packed already.
func TestAnAppIsPackedOnceForItsRelease(t *testing.T) {
	w := newDesktopWorld(t)
	w.due = nil
	w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
	for range 2 {
		if err := w.r.prepareApp(t.Context(), w.rel.Commit); err != nil {
			t.Fatal(err)
		}
	}
	w.step()
	w.expect("built", w.ran("build-client.sh ade"), "0.2.0.8")
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8")
}

// A packed app has gigabytes, and the next build waits while the disk is short of them.
func TestThePackedAppOfARefusedCanaryGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newDesktopWorld(t)
		w.r.Poll, w.due = time.Minute, nil
		w.r.latest = func(context.Context) (DesktopRelease, error) { return DesktopRelease{}, errors.New("offline") }
		packed := func() int {
			left, _ := os.ReadDir(packedPath(w.r.Dir))
			return len(left)
		}
		w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- w.r.Watch(ctx) }()
		defer func() {
			stop()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}()
		time.Sleep(10 * time.Minute)
		if packed() != 1 {
			t.Fatal("no app is packed for the canary")
		}
		publication := func(released *time.Time) {
			b := Build{Commit: w.rel.Commit, Version: w.rel.Version}
			if err := devrelease.WriteJSON(publicationPath(w.r.Dir), Publication{Build: b, Released: released}); err != nil {
				t.Fatal(err)
			}
		}
		// A host that failed after the release says nothing about the app.
		publication(new(time.Now()))
		w.rollout(w.rel.Commit, w.rel.Version, PhaseFailed)
		time.Sleep(10 * time.Minute)
		if packed() != 1 {
			t.Error("the app of a release is gone before it was published")
		}
		publication(nil)
		time.Sleep(10 * time.Minute)
		if packed() != 0 {
			t.Error("the app of a canary that was refused is still there")
		}
		// Somebody asks for the same commit again.
		w.rollout(w.rel.Commit, w.rel.Version, PhaseCanary)
		time.Sleep(10 * time.Minute)
		if packed() != 1 {
			t.Error("the app is not packed for the second try")
		}
	})
}

// Whoever comes while the tests of a part run gets their result.
func TestTestsThatRunAreNotStartedTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runs := 0
		r := &DesktopRunner{Dir: t.TempDir(), Log: t.Logf, run: func(_ context.Context, _, script string, _ []string, _ ...string) (string, error) {
			if script == "clients-passed.sh" {
				return "", errors.New("not on GitHub")
			}
			runs++
			time.Sleep(time.Minute)
			return "", nil
		}}
		errs := make(chan error, 2)
		for range 2 {
			go func() { errs <- r.runTests(t.Context(), "abcdef0123", "shared", "") }()
		}
		if err := errors.Join(<-errs, <-errs); err != nil || runs != 1 {
			t.Errorf("%d runs, %v", runs, err)
		}
	})
}

func TestPassedTestsAreKeptForTheLastCommits(t *testing.T) {
	r := &DesktopRunner{Dir: t.TempDir()}
	for _, commit := range strings.Fields("a b c d e") {
		for _, part := range []string{desktopApp, sharedPart} {
			if err := r.pass(commit, part); err != nil {
				t.Fatal(err)
			}
		}
	}
	if r.passed("a", desktopApp) || !r.passed("b", desktopApp) || !r.passed("e", sharedPart) || r.passed("e", "studio") {
		t.Errorf("kept %+v", loadPassed(r.Dir))
	}
}

func TestOtherClientsGiveWayToANewerDesktopApp(t *testing.T) {
	w := newDesktopWorld(t)
	w.r.giveWay = true
	// A release comes out whenever the desktop app is done.
	releases := 0
	w.onCall = func(call string) {
		if strings.HasPrefix(call, "publish-client.sh ade") {
			releases++
			w.rel.Version = fmt.Sprintf("0.2.0.%d", 8+releases)
		}
	}
	// The stand-in for publish-client.sh says that the newest release has its app, and here that is already the next one.
	w.r.latest = func(context.Context) (DesktopRelease, error) {
		rel := w.rel
		rel.HasApp = false
		return rel, nil
	}
	for range maxGivenWay {
		w.step()
	}
	w.expect("only the desktop app is published", w.ran("publish-client.sh"), "ade 0.2.0.8", "ade 0.2.0.9", "ade 0.2.0.10")
	w.calls = nil
	w.step()
	w.expect("the others do not wait for ever", w.ran("publish-client.sh"), "ade 0.2.0.11", "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
	if w.r.state.GivenWay != 0 || !w.r.state.Settled {
		t.Errorf("state %+v", w.r.state)
	}
}

func TestAClientGivesWayAfterItsTests(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.r.giveWay, w.rel.HasApp = true, true
	// So the newer release is seen only after the tests.
	w.r.Poll = time.Hour
	w.due = []string{"studio studio"}
	w.onCall = func(call string) {
		if strings.HasPrefix(call, "test-clients.sh --own-home studio") {
			w.rel.Version, w.rel.HasApp = "0.2.0.9", false
		}
	}
	w.step()
	w.expect("published", w.ran("publish-client.sh"))
	w.onCall = nil
	w.step()
	w.expect("published with the next release", w.ran("publish-client.sh"), "ade 0.2.0.9", "studio 0.1.0.104")
	w.expect("what passed is not tested again", w.ran("test-clients.sh --own-home"), "studio", "ade", "shared")
}

func TestAClientGivesWayDuringItsTests(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.r.giveWay, w.rel.HasApp = true, true
	w.due = []string{"studio studio"}
	var newer atomic.Bool
	w.r.latest = func(context.Context) (DesktopRelease, error) {
		rel := w.rel
		if newer.Load() {
			rel.Version, rel.HasApp = "0.2.0.9", false
		}
		return rel, nil
	}
	run := w.r.run
	w.r.run = func(ctx context.Context, tree, script string, env []string, args ...string) (string, error) {
		if script == "test-clients.sh" && !newer.Load() {
			newer.Store(true)
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(20 * time.Second):
				return "", errors.New("the tests went on")
			}
		}
		return run(ctx, tree, script, env, args...)
	}
	w.step()
	c := w.r.state.Clients[0]
	if c.Phase != "" || c.Tries != 0 || w.r.state.GivenWay != 1 || len(w.r.state.Tested) != 0 {
		t.Errorf("the tests that were ended count: %+v of %+v", c, w.r.state)
	}
	w.step()
	w.expect("published with the next release", w.ran("publish-client.sh"), "ade 0.2.0.9", "studio 0.1.0.104")
	w.expect("tested", w.ran("test-clients.sh --own-home"), "ade", "shared", "studio")
}

// Somebody who builds the clients by hand gets all of them.
func TestClientsBuiltByHandDoNotGiveWay(t *testing.T) {
	w := newDesktopWorld(t)
	w.onCall = func(call string) {
		if strings.HasPrefix(call, "publish-client.sh ade") {
			w.rel.Version = "0.2.0.9"
		}
	}
	if _, err := w.r.Now(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.8", "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
}

func TestAWatchTestsAheadAndEnds(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.rel.HasApp, w.due = true, nil
	defer w.building(w.rel.Commit)()
	ctx, stop := context.WithCancel(t.Context())
	w.r.latest = func(context.Context) (DesktopRelease, error) { return DesktopRelease{}, errors.New("offline") }
	w.onCall = func(call string) {
		if call == "test-clients.sh --own-home shared" {
			stop()
		}
	}
	if err := w.r.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	w.expect("tested", w.ran("test-clients.sh --own-home"), "ade", "shared")
	if w.r.passed(w.rel.Commit, sharedPart) {
		t.Error("tests that were cut off have passed")
	}
}

// A watch that goes on in a newer build replaces its process, which would leave the tests to nobody.
func TestAHoldWaitsForTheTestsAheadAndKeepsOthersFromStarting(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.rel.HasApp, w.due = true, nil
	defer w.building(w.rel.Commit)()
	w.r.latest = func(context.Context) (DesktopRelease, error) { return DesktopRelease{}, errors.New("offline") }
	tested, rested := make(chan string), make(chan bool)
	w.onCall = func(call string) {
		if part, ok := strings.CutPrefix(call, "test-clients.sh --own-home "); ok {
			tested <- part
			rested <- w.r.Hold(true)
		}
	}
	w.r.Hold(true)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.r.Watch(ctx) }()
	select {
	case part := <-tested:
		t.Fatalf("%s is tested while held", part)
	case <-time.After(500 * time.Millisecond):
	}
	w.r.Hold(false)
	for _, want := range []string{"ade", "shared"} {
		if part := <-tested; part != want {
			t.Errorf("tested %q, want %q", part, want)
		}
		if <-rested {
			t.Errorf("the tests of %s do not count", want)
		}
	}
	w.rollout(w.rel.Commit, w.rel.Version, PhaseRolling)
	for deadline := time.Now().Add(time.Minute); !w.r.Hold(true); time.Sleep(w.r.Poll) {
		if time.Now().After(deadline) {
			t.Fatal("tests that ended still count")
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
