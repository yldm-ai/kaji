package remotedesktop

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeLock is a screen with a lock screen, which counts how often it is locked by the service.
type fakeLock struct {
	*fakeBackend
	mu     sync.Mutex
	locked bool
	locks  int
	// looked runs once, before the lock screen is looked at after the time at.
	looked func()
	at     time.Time
}

func (f *fakeLock) Locked() bool {
	f.mu.Lock()
	looked := f.looked
	if looked != nil && time.Now().After(f.at) {
		f.looked = nil
		f.mu.Unlock()
		looked()
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	return f.locked
}

func (f *fakeLock) Lock() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked = true
	f.locks++
	return nil
}

func (f *fakeLock) set(locked bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked = locked
}

func (f *fakeLock) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.locks
}

func TestLocksAgainWhatAViewerUnlocked(t *testing.T) {
	type rig struct {
		t      *testing.T
		s      *Service
		screen *fakeLock
		stays  bool
	}
	// view opens a video session of client and returns what ends it, as a viewer that leaves and a connection that drops both do.
	view := func(r *rig, client string) func() {
		ctx, end := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := r.s.Video(Owner{ClientID: client, Send: func([]byte) bool { return true }}, 1, func(stopped context.Context) error {
				select {
				case <-ctx.Done():
				case <-stopped.Done():
				}
				return nil
			}); err != nil {
				r.t.Error(err)
			}
		}()
		time.Sleep(2 * time.Second)
		return func() { end(); <-done }
	}
	unlock := func(r *rig, client string) {
		r.s.UnlockAnswered(client)
		time.Sleep(time.Second)
		r.screen.set(false)
		time.Sleep(3 * time.Second)
	}
	long := 2 * defaultRelockGrace
	for name, c := range map[string]struct {
		unlocked bool // the computer is not locked when the viewer comes
		run      func(*rig)
		locks    int
	}{
		"after a viewer who unlocked it": {locks: 1, run: func(r *rig) {
			leave := view(r, "phone")
			unlock(r, "phone")
			time.Sleep(time.Hour)
			leave()
			time.Sleep(defaultRelockGrace - 5*time.Second)
			if r.screen.count() != 0 {
				r.t.Error("locked before the viewer could come back")
			}
			time.Sleep(10 * time.Second)
		}},
		"when the answer is heard of after the unlocking": {locks: 1, run: func(r *rig) {
			leave := view(r, "phone")
			r.screen.set(false)
			time.Sleep(3 * time.Second)
			r.s.UnlockAnswered("phone")
			leave()
			time.Sleep(long)
		}},
		"not one that was in use": {unlocked: true, run: func(r *rig) {
			leave := view(r, "phone")
			r.s.UnlockAnswered("phone")
			leave()
			time.Sleep(long)
		}},
		"not one that somebody at it unlocked": {run: func(r *rig) {
			leave := view(r, "phone")
			r.screen.set(false)
			time.Sleep(3 * time.Second)
			leave()
			time.Sleep(long)
		}},
		"not one that was locked and unlocked at it after the viewer left": {run: func(r *rig) {
			leave := view(r, "phone")
			unlock(r, "phone")
			leave()
			time.Sleep(5 * time.Second)
			r.screen.set(true)
			time.Sleep(5 * time.Second)
			r.screen.set(false)
			time.Sleep(long)
		}},
		"not while the viewer is back after a drop, then after it": {locks: 1, run: func(r *rig) {
			leave := view(r, "phone")
			unlock(r, "phone")
			leave()
			time.Sleep(defaultRelockGrace / 2)
			// The app connects as a new client and is asked nothing.
			leave = view(r, "phone again")
			time.Sleep(time.Hour)
			if r.screen.count() != 0 {
				r.t.Error("locked under a viewer who came back")
			}
			leave()
			time.Sleep(long)
		}},
		"not under a viewer who comes back at the last moment, then after them": {locks: 1, run: func(r *rig) {
			leave := view(r, "phone")
			unlock(r, "phone")
			// Between two looks, so that it is certain which of them is the last one.
			time.Sleep(lockPoll / 2)
			leave()
			back := make(chan func())
			r.screen.mu.Lock()
			// The look that comes with the end of the wait is the first one after this.
			r.screen.at = time.Now().Add(defaultRelockGrace - lockPoll)
			r.screen.looked = func() {
				go func() { back <- view(r, "phone again") }()
				synctest.Wait()
			}
			r.screen.mu.Unlock()
			leave = <-back
			time.Sleep(time.Hour)
			if r.screen.count() != 0 {
				r.t.Error("locked under a viewer who came back")
			}
			leave()
			time.Sleep(long)
		}},
		"after the last of two viewers": {locks: 1, run: func(r *rig) {
			first := view(r, "phone")
			unlock(r, "phone")
			second := view(r, "laptop")
			first()
			time.Sleep(time.Hour)
			if r.screen.count() != 0 {
				r.t.Error("locked under the second viewer")
			}
			second()
			time.Sleep(long)
		}},
		"after a session that goes on with the screen": {locks: 1, run: func(r *rig) {
			leave := view(r, "phone")
			unlock(r, "phone")
			for range 20 {
				if _, err := r.s.SessionScreenshot(Controller{ID: "s", Name: "Fix it"}, 0); err != nil {
					r.t.Error(err)
				}
				if leave != nil {
					leave()
					leave = nil
				}
				time.Sleep(defaultSessionIdle / 2)
			}
			if r.screen.count() != 0 {
				r.t.Error("locked under a session that uses the screen")
			}
			time.Sleep(defaultSessionIdle + long)
		}},
		"after an answer of somebody who sees nothing": {run: func(r *rig) {
			leave := view(r, "phone")
			r.s.UnlockAnswered("somebody")
			r.screen.set(false)
			time.Sleep(3 * time.Second)
			leave()
			time.Sleep(long)
		}},
		"not when the setting says so": {run: func(r *rig) {
			r.stays = true
			leave := view(r, "phone")
			unlock(r, "phone")
			leave()
			time.Sleep(long)
		}},
		"once for each time": {locks: 2, run: func(r *rig) {
			for range 2 {
				leave := view(r, "phone")
				unlock(r, "phone")
				leave()
				time.Sleep(long)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &rig{t: t, screen: &fakeLock{fakeBackend: newFake(200, 100), locked: !c.unlocked}}
				r.s = New(Options{Backend: r.screen, Enabled: func() bool { return true }, SessionsEnabled: func() bool { return true }, StaysUnlocked: func() bool { return r.stays }})
				c.run(r)
				if got := r.screen.count(); got != c.locks {
					t.Fatalf("locked %d times, want %d", got, c.locks)
				}
				r.s.relockMu.Lock()
				defer r.s.relockMu.Unlock()
				if r.s.relock != (relock{}) {
					t.Fatalf("still watching: %+v", r.s.relock)
				}
			})
		})
	}
}
