//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
)

// keptPasses is for how many commits the tests that passed are remembered: the one of the newest release, those that are released meanwhile, and the next.
const keptPasses = 4

// testsPassed has the parts of the clients whose tests passed for a commit.
type testsPassed struct {
	Commit string   `json:"commit"`
	Parts  []string `json:"parts"`
}

func testsPassedPath(dir string) string { return filepath.Join(dir, "desktop-tested.json") }

// loadPassed returns what passed, the newest commit last. A file that cannot be read costs only another run of the tests.
func loadPassed(dir string) []testsPassed {
	var all []testsPassed
	if data, err := os.ReadFile(testsPassedPath(dir)); err != nil || jsonv2.Unmarshal(data, &all) != nil {
		return nil
	}
	return all
}

// passed reports whether the tests of part have passed for commit.
func (r *DesktopRunner) passed(commit, part string) bool {
	return slices.ContainsFunc(loadPassed(r.Dir), func(p testsPassed) bool { return p.Commit == commit && slices.Contains(p.Parts, part) })
}

// pass remembers that the tests of part have passed for commit. The caller holds the lane of the tests.
func (r *DesktopRunner) pass(commit, part string) error {
	all := loadPassed(r.Dir)
	i := slices.IndexFunc(all, func(p testsPassed) bool { return p.Commit == commit })
	if i < 0 {
		i, all = len(all), append(all, testsPassed{Commit: commit})
	}
	all[i].Parts = append(all[i].Parts, part)
	return devrelease.WriteJSON(testsPassedPath(r.Dir), all[max(0, len(all)-keptPasses):])
}

// runTests runs the tests of part for the commit that tree has, unless they have passed before, here or on GitHub. The tests wait in real time, so only one part runs at once: whoever comes while it does waits, and finds the result.
func (r *DesktopRunner) runTests(ctx context.Context, commit, part, tree string) error {
	select {
	case r.testLane() <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-r.testLane() }()
	if r.passed(commit, part) {
		return nil
	}
	if _, err := r.script(ctx, tree, "clients-passed.sh", nil, "HEAD", part); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.Log("testing the part %s of the clients of %s", part, short(commit))
		if _, err := r.heavy(ctx, tree, "test-clients.sh", nil, "--own-home", part); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("the tests of %s did not pass: %w", part, err)
		}
	}
	return r.pass(commit, part)
}

func (r *DesktopRunner) testLane() chan struct{} {
	r.laneOnce.Do(func() { r.lane = make(chan struct{}, 1) })
	return r.lane
}

// watchAhead tests and packs the desktop app of each commit while the daemon is built, checked and tried as a canary, until ctx ends. That takes about as long, so the app of a release needs only to be published.
func (r *DesktopRunner) watchAhead(ctx context.Context) {
	tick := time.NewTicker(r.Poll)
	defer tick.Stop()
	var last string
	for {
		if r.dropPacked() {
			// Somebody can ask for the same commit again.
			last = ""
		}
		if commit := r.candidate(); commit != "" && commit != last && r.begin() {
			last = commit
			err := r.prepareApp(ctx, commit)
			r.end()
			// What fails here says nothing for good, as the computer is busy. It runs again when the commit is released.
			if err != nil && ctx.Err() == nil {
				r.Log("the desktop app of %s was not ready before its release: %v", short(commit), err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// candidate returns the commit that the rollout in the same directory builds or tries as a canary, or "".
func (r *DesktopRunner) candidate() string {
	// A build that is made during the rollout of the one before is not in the state yet.
	if b, ok := devrelease.ActiveRolloutBuild(r.Dir); ok {
		return b.Commit
	}
	if st, err := LoadState(r.Dir); err == nil && st.Rollout != nil && st.Rollout.unfinished() {
		return st.Rollout.Commit
	}
	return ""
}

// errDropped ends the tests of a commit that will not be released.
var errDropped = errors.New("the rollout gave the commit up")

// prepareApp runs the tests that the desktop app of commit has to pass, and packs it once the daemon passed its checks. It stops when the commit does not become a release.
func (r *DesktopRunner) prepareApp(ctx context.Context, commit string) error {
	disk := Source{Dir: r.Dir, MinFree: r.MinFree}
	if err := disk.diskFull(disk.space); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	released := make(chan struct{})
	go func() {
		tick := time.NewTicker(r.Poll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			st, err := LoadState(r.Dir)
			if err != nil {
				continue
			}
			ro := st.Rollout
			if ro != nil && ro.Commit == commit {
				if ro.Phase == PhaseFailed {
					cancel(errDropped)
				} else if ro.Version != "" && !ro.unfinished() {
					close(released)
					return
				}
			} else if next, ok := devrelease.ActiveRolloutBuild(r.Dir); ok && next.Commit != commit {
				cancel(errDropped)
			}
		}
	}()
	tree, cleanup, err := r.checkout(ctx, commit)
	if err != nil {
		return fmt.Errorf("check out %s: %w", short(commit), err)
	}
	defer cleanup()
	// A Mac that cannot sign releases no client.
	if _, err := r.script(ctx, tree, "build-client.sh", r.signing(), "--check"); err != nil {
		return causeOr(ctx, err)
	}
	for _, part := range []string{desktopApp, sharedPart} {
		if err := r.runTests(ctx, commit, part, tree); err != nil {
			return causeOr(ctx, err)
		}
	}
	version, err := r.canaryOf(ctx, commit, released)
	if err == nil && version != "" {
		err = r.packAhead(ctx, commit, version, tree)
	}
	if err != nil {
		return causeOr(ctx, err)
	}
	return nil
}

// canaryOf waits until commit has passed its checks and goes out as a canary, and returns its version. It is "" for a commit that is released already, whose app the release packs by itself: released is closed for it, as the tests can take so long that another rollout has begun since.
func (r *DesktopRunner) canaryOf(ctx context.Context, commit string, released <-chan struct{}) (string, error) {
	tick := time.NewTicker(r.Poll)
	defer tick.Stop()
	for {
		st, err := LoadState(r.Dir)
		if ro := st.Rollout; err == nil && ro != nil && ro.Commit == commit && ro.Version != "" {
			switch {
			case ro.Phase == PhaseUploading || ro.Phase == PhaseCanary:
				return ro.Version, nil
			case !ro.unfinished():
				return "", nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-released:
			return "", nil
		case <-tick.C:
		}
	}
}

func packedPath(dir string) string { return filepath.Join(dir, "desktop-packed") }

// packedName is the folder with what was packed as version from commit.
func packedName(commit, version string) string { return version + "-" + commit }

func distPath(tree, client string) string { return filepath.Join(tree, "apps", client, "dist") }

// packAhead packs the desktop app in tree and keeps it for the release, unless an earlier watch did. It takes the place of the one before, as each has gigabytes.
func (r *DesktopRunner) packAhead(ctx context.Context, commit, version, tree string) error {
	r.packing.Lock()
	defer r.packing.Unlock()
	packed := filepath.Join(packedPath(r.Dir), packedName(commit, version))
	if _, err := os.Stat(packed); err == nil {
		return nil
	}
	if err := os.RemoveAll(packedPath(r.Dir)); err != nil {
		return err
	}
	r.Log("building %s %s from %s before its release", desktopApp, version, short(commit))
	if _, err := r.heavy(ctx, tree, "build-client.sh", r.signing(), desktopApp, version); err != nil {
		return err
	}
	if err := os.MkdirAll(packedPath(r.Dir), 0o700); err != nil {
		return err
	}
	// The rename shows only what is complete.
	return os.Rename(distPath(tree, desktopApp), packed)
}

// dropPacked removes the app that was packed for a canary that was refused, and reports whether there was one. The next build would wait for its gigabytes when the disk is short of them, and only that build would take its place.
func (r *DesktopRunner) dropPacked() bool {
	st, err := LoadState(r.Dir)
	if err != nil || st.Rollout == nil || st.Rollout.Phase != PhaseFailed {
		return false
	}
	ro := st.Rollout
	packed := filepath.Join(packedPath(r.Dir), packedName(ro.Commit, ro.Version))
	if _, err := os.Stat(packed); err != nil {
		return false
	}
	// A rollout can also fail on a host after the release, which still gets its app.
	pub, err := LoadPublication(r.Dir)
	if err != nil || pub.is(Build{Commit: ro.Commit, Version: ro.Version}) && pub.Released != nil {
		return false
	}
	r.packing.Lock()
	defer r.packing.Unlock()
	return os.RemoveAll(packed) == nil
}

// takePacked moves the client of name that was packed as version from commit into tree, where publish-client.sh looks for it, and reports whether there was one. It waits for the one that is packed right now.
func (r *DesktopRunner) takePacked(name, commit, version, tree string) bool {
	if name != desktopApp {
		return false
	}
	r.packing.Lock()
	defer r.packing.Unlock()
	dist := distPath(tree, name)
	if errors.Join(os.RemoveAll(dist), os.MkdirAll(filepath.Dir(dist), 0o755)) != nil {
		return false
	}
	return os.Rename(filepath.Join(packedPath(r.Dir), packedName(commit, version)), dist) == nil
}

// causeOr returns why ctx was ended, or err while it was not.
func causeOr(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}
