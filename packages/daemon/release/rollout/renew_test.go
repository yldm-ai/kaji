//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
)

// merge makes commit the newest one while the watch runs.
func (f *fixture) merge(commit string) {
	handoff.Lock()
	defer handoff.Unlock()
	f.head = commit
}

// slowTarget takes time for everything that a release goes through. during is called around each part.
type slowTarget struct {
	fakeTarget
	during func(what string)
}

func (s *slowTarget) Complete(_ context.Context, b Build) (Build, error) {
	s.during("complete")
	return b, nil
}

func (s *slowTarget) Upload(context.Context, Build) error {
	s.during("upload")
	return nil
}

func (s *slowTarget) Promote(context.Context, Build) error {
	s.during("promote")
	return nil
}

// A renewal cuts off whatever runs, so a watch does not even look for a newer build while a release is built, uploaded, tried or rolled out, nor in its first hours.
func TestAWatchLooksForANewerBuildOnlyBetweenTwoSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fixture{head: "c0", start: time.Now()}
		r := f.runner(t, t.TempDir())
		at, did := "", map[string]int{}
		during := func(what string) {
			at = what
			did[what]++
			pause(20 * time.Minute)
			at = ""
		}
		f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() { during("roll") }}}
		r.Target = &slowTarget{during: during}
		r.Accept = func(ctx context.Context, b Build, note func(Acceptance)) Acceptance {
			during("accept")
			return accepted(ctx, b, note)
		}
		looks := 0
		r.Renewal = &Renewal{Log: t.Logf, Newer: func() string {
			looks++
			if at != "" {
				t.Errorf("looked during the step %s", at)
			}
			if age := time.Since(f.start); age < 6*time.Hour {
				t.Errorf("looked after %s", age)
			}
			return ""
		}}
		watchWith(t, r, func() {
			for i := range 7 {
				pause(2 * time.Hour)
				f.merge(fmt.Sprintf("c%d", i+1))
			}
			pause(2 * time.Hour)
		})
		if looks == 0 {
			t.Error("never looked")
		}
		for _, what := range []string{"complete", "upload", "accept", "promote", "roll"} {
			if did[what] < 7 {
				t.Errorf("%s ran %d times", what, did[what])
			}
		}
	})
}

// desktopBeside is a DesktopRunner whose looks for a release take as long as took, and the times at which they began.
func desktopBeside(t *testing.T, took *time.Duration) (*DesktopRunner, *[]time.Time) {
	began := &[]time.Time{}
	return &DesktopRunner{Dir: t.TempDir(), Poll: time.Minute, Log: t.Logf, latest: func(context.Context) (DesktopRelease, error) {
		*began = append(*began, time.Now())
		time.Sleep(*took)
		return DesktopRelease{}, errors.New("offline")
	}}, began
}

// besideWatch runs the clients beside the watch of r while fn runs.
func besideWatch(t *testing.T, r *Runner, d *DesktopRunner, fn func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Watch(ctx) }()
	watchWith(t, r, fn)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestARenewalWaitsForTheClientsBesideTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, dir, took := time.Now(), t.TempDir(), 7*time.Hour
		f := &fixture{head: "c0"}
		r := f.runner(t, dir)
		d, began := desktopBeside(t, &took)
		var rehearsed, replaced []time.Duration
		r.Renewal = &Renewal{
			Log: t.Logf, Desktop: d, Newer: func() string { return "/new" },
			Rehearse: func(context.Context, string) error {
				rehearsed = append(rehearsed, time.Since(start))
				// A request of this moment is for the build that goes on.
				return RequestDesktop(d.Dir)
			},
			Replace: func(string) error {
				replaced = append(replaced, time.Since(start))
				if d.busy != 0 || !d.held {
					t.Errorf("replaced with %d things of the clients under way, held: %v", d.busy, d.held)
				}
				if len(*began) != 1 {
					t.Errorf("the clients of another release were begun: %v", *began)
				}
				if _, err := os.Stat(desktopRequestPath(d.Dir)); err != nil {
					t.Errorf("the request is lost: %v", err)
				}
				took = 0
				return errors.New("not today")
			},
		}
		besideWatch(t, r, d, func() {
			pause(8 * time.Hour)
			if st := state(t, dir); st.Watch == nil || !strings.Contains(st.Watch.Refused, "/new: not today") {
				t.Errorf("the state says %+v", st.Watch)
			}
		})
		if len(rehearsed) != 1 || rehearsed[0] < RenewAfter || rehearsed[0] > RenewAfter+time.Minute {
			t.Errorf("rehearsed at %v", rehearsed)
		}
		if len(replaced) != 1 || replaced[0] < 7*time.Hour || replaced[0] > 7*time.Hour+time.Minute {
			t.Errorf("replaced at %v", replaced)
		}
		if len(*began) < 50 {
			t.Errorf("the clients did not go on after the renewal failed: %v", *began)
		}
	})
}

func TestABuildThatIsRefusedLeavesTheWatchAsItWas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, took := t.TempDir(), time.Duration(0)
		f := &fixture{head: "c0", nodes: []Node{rolled()}}
		r := f.runner(t, dir)
		r.Version = "0.2.0.1"
		d, began := desktopBeside(t, &took)
		newer := ""
		var rehearsed []string
		r.Renewal = &Renewal{
			Log: t.Logf, Desktop: d, Newer: func() string { return newer },
			Rehearse: func(_ context.Context, binary string) error {
				rehearsed = append(rehearsed, binary)
				return errors.New("unknown flag: --poll")
			},
			Replace: func(binary string) error {
				t.Errorf("%s took over", binary)
				return errors.New("no")
			},
		}
		besideWatch(t, r, d, func() {
			pause(7 * time.Hour)
			newer = "/v2"
			pause(time.Hour)
			if want := []string{"/v2"}; !slices.Equal(rehearsed, want) {
				t.Fatalf("rehearsed %q, want %q", rehearsed, want)
			}
			if st := state(t, dir).Watch; st == nil || st.Version != "0.2.0.1" || !strings.Contains(st.Refused, "/v2: unknown flag: --poll") {
				t.Errorf("the state says %+v", st)
			}
			if n := len(*began); n < 8*60-5 {
				t.Errorf("the clients were held back: %d looks in 8 hours", n)
			}
			f.merge("c1")
			pause(time.Hour)
			if ro := state(t, dir).Rollout; ro == nil || ro.Commit != "c1" || ro.Phase != PhaseDone {
				t.Errorf("the watch did not go on: %+v", ro)
			}
			newer = "/v3"
			pause(time.Hour)
			if want := []string{"/v2", "/v3"}; !slices.Equal(rehearsed, want) {
				t.Errorf("rehearsed %q, want %q", rehearsed, want)
			}
		})
		if st := state(t, dir); st.Watch != nil {
			t.Errorf("a watch that ended is still in the state: %+v", st.Watch)
		}
	})
}

// A watch that waits for the clients gives them free when the daemon went back to its previous build meanwhile.
func TestANewerBuildThatIsWithdrawnHoldsNothingBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		took := 7 * time.Hour
		r := (&fixture{head: "c0"}).runner(t, t.TempDir())
		d, began := desktopBeside(t, &took)
		newer := "/v2"
		r.Renewal = &Renewal{
			Log: t.Logf, Desktop: d, Newer: func() string { return newer },
			Rehearse: func(context.Context, string) error { return nil },
			Replace:  func(string) error { t.Error("replaced"); return nil },
		}
		besideWatch(t, r, d, func() {
			pause(6*time.Hour + 30*time.Minute)
			newer, took = "", 0
			pause(time.Hour)
		})
		if len(*began) < 20 {
			t.Errorf("the clients stayed held: %v", *began)
		}
	})
}

// The process is gone with the renewal, so what the next one needs is on the disk before it.
func TestARenewalKeepsThePreparedBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, next := t.TempDir(), t.TempDir()
		f := &fixture{head: "c0", start: time.Now()}
		r := f.runner(t, dir)
		r.Check = 24 * time.Hour
		var rolled []string
		f.nodes = []Node{&slowNode{fakeNode: fakeNode{id: "a"}, roll: func() {
			rolled = append(rolled, state(t, r.Dir).Rollout.Commit)
			if len(rolled) == 1 {
				f.merge("c2")
				pause(10 * time.Minute)
				f.merge("c3")
			}
		}}}
		r.Renewal = &Renewal{
			Log: t.Logf, Newer: func() string { return "/new" },
			Rehearse: func(context.Context, string) error { return nil },
			Replace: func(string) error {
				data, err := os.ReadFile(statePath(dir))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(statePath(next), data, 0o600); err != nil {
					t.Fatal(err)
				}
				return errors.New("only looked")
			},
		}
		watchWith(t, r, func() {
			pause(5*time.Hour + 55*time.Minute)
			// It is rolled out until after six hours, and the renewal comes before the step that rolls out c2.
			f.merge("c1")
			pause(time.Hour)
		})
		rolled = rolled[:1]
		r = f.runner(t, next)
		r.Check = 24 * time.Hour
		watchWith(t, r, func() { pause(time.Hour) })
		if fmt.Sprint(rolled) != "[c1 c2 c3]" {
			t.Errorf("rolled %v", rolled)
		}
	})
}

// What an earlier watch prepared can be gone, or can be a development build while this watch makes releases. Only Build knows.
func TestABuildOfAnEarlierWatchComesFromTheSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		if err := devrelease.WriteJSON(statePath(dir), State{Head: "c1", Rollout: &Rollout{Commit: "c1", Version: "v-c1", Phase: PhaseDone}, Prepared: "c2"}); err != nil {
			t.Fatal(err)
		}
		f := &fixture{head: "c3", nodes: []Node{rolled()}}
		r := f.runner(t, dir)
		r.Check = 24 * time.Hour
		watchWith(t, r, func() { pause(time.Hour) })
		if fmt.Sprint(f.builds) != "[c2 c3]" {
			t.Errorf("built %v", f.builds)
		}
	})
}

// A build that was prepared by an earlier watch and is gone needs room like any other. Until there is some, the hosts that wait for the last build get it, and the commit keeps its place.
func TestABuildOfAnEarlierWatchWaitsForRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		waits := &Rollout{Commit: "c1", Version: "v-c1", Phase: PhaseWaiting, Nodes: []NodeState{{ID: "a", Name: "a", Outcome: Waiting}}}
		if err := devrelease.WriteJSON(statePath(dir), State{Head: "c1", Rollout: waits, Prepared: "c2"}); err != nil {
			t.Fatal(err)
		}
		node := rolled()
		f := &fixture{head: "c3", nodes: []Node{node}, builds: []string{"c1"}}
		r := f.runner(t, dir)
		r.Check = 24 * time.Hour
		short := true
		r.Room = func(_ context.Context, commit string) error {
			if short && !slices.Contains(f.builds, commit) {
				return noRoomError{min: 12e9}
			}
			return nil
		}
		build := r.Build
		r.Build = func(ctx context.Context, commit string) (Build, error) {
			if err := r.Room(ctx, commit); err != nil {
				t.Errorf("%s is built without room", commit)
				return Build{}, err
			}
			return build(ctx, commit)
		}
		watchWith(t, r, func() {
			pause(time.Hour)
			if st := state(t, dir); st.Rollout.Commit != "c1" || st.Rollout.Phase != PhaseDone || st.Prepared != "c2" || fmt.Sprint(node.calls) != "[c1]" {
				t.Errorf("without room: rollout %+v, prepared %q, the host got %v", st.Rollout, st.Prepared, node.calls)
			}
			short = false
			pause(time.Hour)
		})
		if fmt.Sprint(f.builds) != "[c1 c2 c3]" || fmt.Sprint(node.calls) != "[c1 c2 new c3 new]" {
			t.Errorf("built %v, the host got %v", f.builds, node.calls)
		}
	})
}

func TestOnlyASignedReleaseGivesTheKeyBack(t *testing.T) {
	secret, key := testKey(t)
	if got := (&Release{key: &key}).Environ([]string{"A=1"}); !slices.Equal(got, []string{"A=1", backendrelease.KeyVariable + "=" + secret}) {
		t.Error("the environment does not have the key as it was")
	}
	if got := (&Release{}).Environ([]string{"A=1"}); !slices.Equal(got, []string{"A=1"}) {
		t.Errorf("without a key: %q", got)
	}
}
