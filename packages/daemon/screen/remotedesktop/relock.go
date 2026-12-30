package remotedesktop

import (
	"log"
	"time"
)

// Locker is a Backend that knows the computer's lock screen and can bring it up.
type Locker interface {
	// Locked reports whether the lock screen is up. It is also true while nobody is signed in at the computer.
	Locked() bool
	Lock() error
}

const (
	// defaultRelockGrace is how long a computer that was unlocked from afar stays unlocked with nobody at it from afar, so that a viewer whose connection dropped can come back.
	defaultRelockGrace = 30 * time.Second
	// lockPoll is how often the lock screen is looked at meanwhile. The system tells nobody without a run loop.
	lockPoll = time.Second
)

// relock is what is known of the lock screen since the first video session began. Service.relockMu guards it.
type relock struct {
	watching bool
	// answered is set once a viewer gave the locked computer an account, and unlocked while the computer is unlocked and was locked before, under the eyes of a viewer. Both together say that it was a viewer who unlocked it: either may be heard of first.
	answered, unlocked bool
}

// CanLockAgain reports whether this computer can be locked again after a viewer unlocked it.
func (s *Service) CanLockAgain() bool {
	_, ok := s.opts.Backend.(Locker)
	return ok
}

// UnlockAnswered hears that a client gave the locked computer the account it asked for.
func (s *Service) UnlockAnswered(clientID string) {
	s.mu.Lock()
	viewing := false
	for k := range s.streams {
		viewing = viewing || k.client == clientID
	}
	s.mu.Unlock()
	if !viewing {
		return
	}
	s.relockMu.Lock()
	defer s.relockMu.Unlock()
	s.relock.answered = s.relock.watching
}

// watchLock follows the lock screen from the first video session until Options.RelockGrace after the last use from afar, and then locks the computer if a viewer had unlocked it.
func (s *Service) watchLock() {
	locker, ok := s.opts.Backend.(Locker)
	if !ok {
		return
	}
	s.relockMu.Lock()
	defer s.relockMu.Unlock()
	if s.relock.watching {
		return
	}
	s.relock = relock{watching: true}
	go func() {
		wasLocked, used := locker.Locked(), time.Now()
		for {
			time.Sleep(lockPoll)
			// A session that operates the computer keeps it unlocked too: it could not go on.
			if s.ScreenWatched() {
				used = time.Now()
			}
			locked, alone := locker.Locked(), time.Since(used)
			s.relockMu.Lock()
			switch {
			case locked:
				s.relock.unlocked = false
			case wasLocked && alone <= 2*lockPoll:
				s.relock.unlocked = true
			}
			wasLocked = locked
			// Whoever came during this look found the watch running and relies on it.
			if alone < s.opts.RelockGrace || s.ScreenWatched() {
				s.relockMu.Unlock()
				continue
			}
			ours := s.relock.answered && s.relock.unlocked
			s.relock = relock{}
			s.relockMu.Unlock()
			if ours && (s.opts.StaysUnlocked == nil || !s.opts.StaysUnlocked()) {
				if err := locker.Lock(); err != nil {
					log.Printf("remote desktop: the computer cannot be locked again: %v", err)
				}
			}
			return
		}
	}()
}
