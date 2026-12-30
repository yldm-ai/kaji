//go:build !js

package schedule

import (
	"log"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Fires that came while no daemon ran, with the computer off or in the gap of an update, are made up for once. The time until which a daemon watched is in the store. What an older daemon left, which did not write it down, is never made up.

// seenEvery is how often the runner writes down that it is watching.
const seenEvery = time.Minute

// missedFire is a schedule that is owed a run, and since when nothing of it can have run.
type missedFire struct {
	scheduleID string
	from       time.Time
	at         time.Time
}

// owed returns the fire of a cadence that nobody was there for since from. A one-time schedule is started by reconcile instead, and a deferred one by its retry.
func (r *Runner) owed(sc protocol.Schedule, from time.Time) (time.Time, bool) {
	if sc.Paused || sc.Completed || sc.Deferred != nil || sc.At != nil || sc.EventOnly() {
		return time.Time{}, false
	}
	spec, err := scheduleSpec(sc)
	if err != nil {
		return time.Time{}, false
	}
	if sc.LastRunAt != nil {
		from = later(from, *sc.LastRunAt)
	}
	return cronwake.Missed(spec, from, r.now())
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// noteMissedLocked puts a schedule that missed a fire since seen into the queue. stored is the schedule as the previous daemon left it and sc what became of it; an edit or a run after seen, by an older daemon, moves the start.
func (r *Runner) noteMissedLocked(sc, stored protocol.Schedule, seen time.Time) {
	if seen.IsZero() || r.inflight[sc.ID] != nil {
		return
	}
	from := later(seen, stored.UpdatedAt)
	if at, ok := r.owed(sc, from); ok {
		r.missed = append(r.missed, missedFire{scheduleID: sc.ID, from: from, at: at})
	}
}

// sortMissedLocked puts the oldest missed fire first.
func (r *Runner) sortMissedLocked() {
	slices.SortStableFunc(r.missed, func(a, b missedFire) int { return a.at.Compare(b.at) })
}

// makeUp starts the oldest missed run when a slot is free and the one before it is over or waits, and reports whether the queue changed.
func (r *Runner) makeUp() bool {
	changed := false
	for {
		r.mu.Lock()
		last := r.inflight[r.madeUp]
		if len(r.missed) == 0 || last != nil && !last.resting() || r.slotsTakenLocked() >= r.maxRunsLocked() {
			r.mu.Unlock()
			return changed
		}
		next := r.missed[0]
		r.missed = r.missed[1:]
		waits := slices.Contains(r.waiting, next.scheduleID) || r.inflight[next.scheduleID] != nil
		r.mu.Unlock()
		changed = true
		sc, ok, err := r.load(next.scheduleID)
		if err != nil || !ok || waits {
			continue
		}
		// It may have run, or its next regular fire may have come near, while it waited here.
		if _, still := r.owed(sc, next.from); !still {
			continue
		}
		r.mu.Lock()
		r.madeUp = next.scheduleID
		r.mu.Unlock()
		r.fire(next.scheduleID)
	}
}

// markSeen writes down that the schedules are watched, at most once in seenEvery unless now is the end. While runs are still owed the old time stays, so that a restart does not forget them.
func (r *Runner) markSeen(now time.Time, end bool) {
	r.mu.Lock()
	since := now.Sub(r.seenAt)
	due := len(r.missed) == 0 && (end || since >= seenEvery || since < 0)
	if due {
		r.seenAt = now
	}
	r.mu.Unlock()
	if !due {
		return
	}
	if err := r.store.MarkSchedulesSeen(now); err != nil {
		log.Printf("schedules: note the time: %v", err)
	}
}

// keepWaiting leaves the runs that still wait for a slot to the next daemon, which starts them as deferred ones.
func (r *Runner) keepWaiting() {
	r.mu.Lock()
	waiting := r.waiting
	r.waiting = nil
	r.mu.Unlock()
	for _, id := range waiting {
		r.deferRun(id, protocol.ScheduleDeferDaemonRestart)
	}
}
