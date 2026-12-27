package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the rows of the Usage window's History tab stand for.
const (
	UsageByModel   = "model"
	UsageByProject = "project"
)

// UsageAllTime is the period of the History tab that begins with the first recorded turn.
const UsageAllTime = 0

// UsageHistoryView is what the History tab last read: the usage of the days that begin at Starts, or of the months.
type UsageHistoryView struct {
	Starts  []time.Time
	Months  bool
	History protocol.UsageHistory
}

// UsageHistoryState holds the History tab of the Usage window for the active host.
type UsageHistoryState struct {
	app *AppState
	// Days is the length of the period, today included, or UsageAllTime, and By what its rows stand for.
	Days *core.Signal[int]
	By   *core.Signal[string]
	// View is nil until the first answer. Err says why the last read failed; NeedsUpdate that the host's daemon keeps no history yet.
	View        *core.Signal[*UsageHistoryView]
	Err         *core.Signal[string]
	NeedsUpdate *core.Signal[bool]
	// asked numbers the reads, so a late answer to an older one is dropped. UI thread only.
	asked int
}

func newUsageHistoryState(cx *core.Scope, app *AppState) *UsageHistoryState {
	return &UsageHistoryState{
		app:         app,
		Days:        core.NewSignal(cx, 30),
		By:          core.NewSignal(cx, UsageByModel),
		View:        core.NewSignal(cx, (*UsageHistoryView)(nil)),
		Err:         core.NewSignal(cx, ""),
		NeedsUpdate: core.NewSignal(cx, false),
	}
}

// Refresh reads the period again.
func (u *UsageHistoryState) Refresh() {
	cl := u.app.Client()
	if cl == nil {
		return
	}
	u.asked++
	asked, days := u.asked, u.Days.GetUntracked()
	months := days == UsageAllTime
	var starts []time.Time
	if months {
		starts = protocol.UsageHistoryMonths(time.Now())
	} else {
		starts = protocol.UsageHistoryDays(time.Now(), days)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		history, err := cl.UsageHistory(ctx, starts)
		u.app.Scope.Post(func() {
			if asked != u.asked || u.app.Client() != cl {
				return
			}
			u.NeedsUpdate.Set(protocol.IsUnsupportedRPCError(err))
			switch {
			case protocol.IsUnsupportedRPCError(err):
				u.Err.Set("")
			case err != nil:
				u.Err.Set(err.Error())
			default:
				u.Err.Set("")
				if months {
					starts = monthsSince(starts, history.Since)
				}
				u.View.Set(&UsageHistoryView{Starts: starts, Months: months, History: history})
			}
		})
	}()
}

// monthsSince leaves out the months that ended before the first recorded turn.
func monthsSince(starts []time.Time, since *time.Time) []time.Time {
	first := len(starts) - 1
	for since != nil && first > 0 && starts[first].After(*since) {
		first--
	}
	return starts[first:]
}

// SetDays shows the last n days, or everything for UsageAllTime.
func (u *UsageHistoryState) SetDays(n int) {
	u.Days.Set(n)
	u.Refresh()
}
