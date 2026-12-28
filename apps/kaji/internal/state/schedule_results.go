package state

import (
	"context"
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

// ScheduleResultDay are the runs that began on one day, the newest first.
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
				view.Loaded, view.Error = true, err.Error()
				r.View.Set(view)
				return
			}
			r.View.Set(ScheduleResultsView{Loaded: true, Days: scheduleResultDays(results.Runs), Quiet: results.Quiet})
		})
	}()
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
