//go:build !js

package schedule

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A run whose session waits, for its usage limit to reset or for an answer of a person, does no work and gives its slot to others. After a reset the sessions take slots again in the order they began to wait, before any run that has not started. An answer goes to the provider at once, so that run counts again even when the slots are taken.

// resting reports whether the run waits without a slot.
func (f *inflightRun) resting() bool { return !f.rests.IsZero() }

// limitOver reports whether the usage limit the run waits for has reset by now.
func (f *inflightRun) limitOver(now time.Time) bool {
	return f.resting() && f.resetAt != nil && !f.resetAt.After(now)
}

// slotsInUseLocked counts the runs that work.
func (r *Runner) slotsInUseLocked() int {
	n := 0
	for _, f := range r.inflight {
		if !f.resting() {
			n++
		}
	}
	return n
}

// slotsTakenLocked counts the slots a new run cannot have: those in use, and those of the runs whose usage limit has reset.
func (r *Runner) slotsTakenLocked() int {
	n, now := r.slotsInUseLocked(), r.now()
	for _, f := range r.inflight {
		if f.limitOver(now) {
			n++
		}
	}
	return n
}

// sessionChanged hears every change of a session and looks at the ones that have a run in flight.
func (r *Runner) sessionChanged(snap protocol.SessionSnapshot) {
	if id, ok := r.runSessions.Load(snap.ID); ok {
		go r.lookAtSession(id.(string), snap.ID)
	}
}

// lookAtSession notes whether the session of a run in flight waits, and hands on the slot when it does.
func (r *Runner) lookAtSession(scheduleID, sessionID string) {
	snap, ok := r.sessions.Get(sessionID)
	if !ok {
		return
	}
	limited := snap.UsageLimit.WaitingForReset()
	asks := len(snap.PendingPermissions) > 0 || len(snap.PendingQuestions) > 0
	r.mu.Lock()
	f := r.inflight[scheduleID]
	if f == nil || f.sessionID != sessionID {
		r.mu.Unlock()
		return
	}
	was := f.resting()
	switch {
	case limited && f.resumes != snap.UsageLimit.RunID:
		if !was {
			f.rests = r.now()
		}
		f.resetAt, f.resumes = snap.UsageLimit.ResetAt, ""
	case limited:
		// It has its slot again, and its turn is about to start.
	case asks:
		if !was {
			f.rests = r.now()
		}
		f.resetAt, f.resumes = nil, ""
	default:
		f.rests, f.resetAt, f.resumes = time.Time{}, nil, ""
	}
	rests := f.resting()
	r.mu.Unlock()
	switch {
	case rests && !was:
		r.releaseSlot()
	case rests != was:
		r.pushRuntime()
	}
}

// mayResume gives the run of a session whose usage limit has reset a slot again, or reports false when others that waited longer come first or no slot is free. A session without such a run needs none.
func (r *Runner) mayResume(sessionID, runID string) bool {
	id, ok := r.runSessions.Load(sessionID)
	if !ok {
		return true
	}
	now := r.now()
	r.mu.Lock()
	f := r.inflight[id.(string)]
	if f == nil || f.sessionID != sessionID || !f.resting() {
		r.mu.Unlock()
		return true
	}
	before := 0
	for _, other := range r.inflight {
		if other != f && other.limitOver(now) && other.waitedLonger(f) {
			before++
		}
	}
	granted := r.slotsInUseLocked()+before < r.maxRunsLocked()
	if granted {
		f.rests, f.resetAt, f.resumes = time.Time{}, nil, runID
	}
	r.mu.Unlock()
	if granted {
		r.pushRuntime()
	}
	return granted
}

func (f *inflightRun) waitedLonger(than *inflightRun) bool {
	if c := f.rests.Compare(than.rests); c != 0 {
		return c < 0
	}
	if c := f.startedAt.Compare(than.startedAt); c != 0 {
		return c < 0
	}
	return f.runID < than.runID
}
