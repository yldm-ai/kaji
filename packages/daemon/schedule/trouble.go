package schedule

import (
	"github.com/yldm-ai/kaji/packages/protocol"
)

// runStopped is the error of a run whose session someone stopped.
const runStopped = "the session was stopped before the run finished"

// SetTroubleListener sets what is told of a schedule that got into trouble (see Schedule.Trouble). Of a schedule that keeps failing it is told once, until the user has seen it.
func (r *Runner) SetTroubleListener(fn func(protocol.Schedule)) {
	r.mu.Lock()
	r.onTrouble = fn
	r.mu.Unlock()
}

// sessionShowsError reports whether the list of sessions shows the user that the run failed.
func (r *Runner) sessionShowsError(run protocol.ScheduleRun) bool {
	if run.SessionID == "" {
		return false
	}
	snap, ok := r.sessions.Get(run.SessionID)
	return ok && !snap.Archived && snap.Status == protocol.SessionStatusError
}

// troubleOf is what the schedule has to tell about the settled run, nil when nothing: it went well, somebody started or stopped it by hand, a session tells it (shown), or its gate failed in a way that is to stay quiet for now.
func troubleOf(sc protocol.Schedule, run protocol.ScheduleRun, shown bool) *protocol.ScheduleTrouble {
	if run.Status != protocol.ScheduleRunFailed && run.Status != protocol.ScheduleRunInterrupted {
		return nil
	}
	if shown || run.Manual || run.Error == runStopped {
		return nil
	}
	if run.SessionID == "" && run.Hook != nil && run.Hook.Decision != protocol.ScheduleHookRun && (!run.Notified || sc.TargetsSession()) {
		return nil
	}
	t := &protocol.ScheduleTrouble{RunID: run.ID, Status: run.Status, Error: firstLine(run.Error), At: run.StartedAt}
	if run.FinishedAt != nil {
		t.At = *run.FinishedAt
	}
	return t
}

// MarkSeen notes that the user has seen the trouble of the schedule.
func (r *Runner) MarkSeen(id string) error {
	r.mu.Lock()
	sc, ok, err := r.load(id)
	if err != nil || !ok || sc.Trouble == nil {
		r.mu.Unlock()
		return err
	}
	sc.Trouble = nil
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	r.fillNextRunLocked(&saved)
	r.mu.Unlock()
	r.notify(saved)
	return nil
}
