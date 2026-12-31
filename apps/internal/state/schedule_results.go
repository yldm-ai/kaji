package state

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ScheduleResultsState holds what came of the runs of all schedules on the active host.
type ScheduleResultsState struct {
	app *AppState
	// View is what the host said last.
	View *core.Signal[ScheduleResultsView]
	// asked numbers the requests, so that an older answer does not replace a newer one.
	asked int
}

// ScheduleResultsView is an answer of a host.
type ScheduleResultsView struct {
	// Loaded is false until the host has answered.
	Loaded bool
	// Error says why the last request failed; Days then holds what an earlier one brought.
	Error string
	Days  []ScheduleResultDay
	Quiet int
}

// ScheduleResultsWaiting is the Key of the runs that wait for the user.
const ScheduleResultsWaiting = "waiting"

// ScheduleResultDay are the runs that began on one day, the newest first, or those that wait for the user.
type ScheduleResultDay struct {
	Key  string
	Runs []protocol.ScheduleRun
}

func newScheduleResults(cx *core.Scope, app *AppState) *ScheduleResultsState {
	return &ScheduleResultsState{app: app, View: core.NewSignalFunc(cx, ScheduleResultsView{}, nil)}
}

// Available reports whether the active host has results to ask for (tracked).
func (r *ScheduleResultsState) Available() bool {
	return r.app.ServerInfo.Get().Features.ScheduleResults
}

// Load asks the host for the results.
func (r *ScheduleResultsState) Load() {
	cl := r.app.Client()
	if cl == nil {
		return
	}
	r.asked++
	asked := r.asked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		results, err := cl.ScheduleResults(ctx)
		r.app.Scope.Post(func() {
			if asked != r.asked || r.app.Client() != cl {
				return
			}
			if err != nil {
				view := r.View.GetUntracked()
				view.Loaded, view.Error = true, r.app.UserError(err)
				r.View.Set(view)
				return
			}
			r.View.Set(ScheduleResultsView{Loaded: true, Days: scheduleResultDays(results.Runs), Quiet: results.Quiet})
		})
	}()
}

// Sections are the runs that wait for the user, if there are any, and the others by day (tracked).
func (r *ScheduleResultsState) Sections() []ScheduleResultDay {
	return scheduleResultSections(r.View.Get().Days, r.app.Sessions.Get(), r.app.Schedules.Get())
}

// scheduleResultSections takes the runs that wait for the user out of their days and puts them first: a run with a question or a request that nobody answered, and a failure that nobody has seen.
func scheduleResultSections(days []ScheduleResultDay, sessions []protocol.SessionSnapshot, schedules []protocol.Schedule) []ScheduleResultDay {
	kinds := map[string]AttentionKind{}
	for _, a := range sessions {
		if k := SessionAttention(a); k <= AttentionFailed {
			kinds[a.ID] = k
		}
	}
	troubles := map[string]bool{}
	for _, sc := range schedules {
		if sc.Trouble != nil {
			troubles[sc.Trouble.RunID] = true
		}
	}
	waits := func(run protocol.ScheduleRun) bool {
		if troubles[run.ID] {
			return true
		}
		kind, ok := kinds[run.SessionID]
		if !ok {
			return false
		}
		if kind == AttentionFailed {
			// Runs in one conversation share its error, which is the newest one's.
			delete(kinds, run.SessionID)
			return run.Status == protocol.ScheduleRunFailed
		}
		return run.Status == protocol.ScheduleRunRunning
	}
	waiting := ScheduleResultDay{Key: ScheduleResultsWaiting}
	var out []ScheduleResultDay
	for _, day := range days {
		rest := ScheduleResultDay{Key: day.Key}
		for _, run := range day.Runs {
			if waits(run) {
				waiting.Runs = append(waiting.Runs, run)
			} else {
				rest.Runs = append(rest.Runs, run)
			}
		}
		if len(rest.Runs) > 0 {
			out = append(out, rest)
		}
	}
	if len(waiting.Runs) > 0 {
		out = append([]ScheduleResultDay{waiting}, out...)
	}
	return out
}

// Opens reports whether the conversation of run can be shown (tracked). The app shows one in its workspace, which a run has not when its schedule only names a folder whose workspace the user archived.
func (r *ScheduleResultsState) Opens(run protocol.ScheduleRun) bool {
	return scheduleRunOpens(run, r.app.Sessions.Get(), r.app.Schedules.Get())
}

func scheduleRunOpens(run protocol.ScheduleRun, sessions []protocol.SessionSnapshot, schedules []protocol.Schedule) bool {
	if run.SessionID == "" {
		return false
	}
	if i := slices.IndexFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.ID == run.SessionID }); i >= 0 {
		return sessions[i].WorkspaceID != ""
	}
	// The list has no archived conversation.
	return run.WorkspaceID != "" || slices.ContainsFunc(schedules, func(sc protocol.Schedule) bool { return sc.ID == run.ScheduleID && sc.WorkspaceID != "" })
}

// Open shows the conversation of run, which may be archived by now.
func (r *ScheduleResultsState) Open(run protocol.ScheduleRun) {
	r.app.showArchived(run.WorkspaceID, run.SessionID)
}

// clear drops the results of the previous host.
func (r *ScheduleResultsState) clear() {
	r.asked++
	r.View.Set(ScheduleResultsView{})
}

// scheduleResultDays groups runs, which come newest first, by the day on which they began here.
func scheduleResultDays(runs []protocol.ScheduleRun) []ScheduleResultDay {
	var days []ScheduleResultDay
	for _, r := range runs {
		key := r.StartedAt.Local().Format(time.DateOnly)
		if n := len(days); n == 0 || days[n-1].Key != key {
			days = append(days, ScheduleResultDay{Key: key})
		}
		day := &days[len(days)-1]
		day.Runs = append(day.Runs, r)
	}
	return days
}
