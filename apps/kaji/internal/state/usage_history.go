package state

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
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

// UsageHistoryState holds the History tab of the Usage window, for the computers that UsageFleet.Host stands for.
type UsageHistoryState struct {
	app *AppState
	// Days is the length of the period, today included, or UsageAllTime, and By what its rows stand for.
	Days *core.Signal[int]
	By   *core.Signal[string]
	// View is nil until the first answer. Err says why the last read failed; NeedsUpdate that the host's daemon keeps no history yet.
	View        *core.Signal[*UsageHistoryView]
	Err         *core.Signal[string]
	NeedsUpdate *core.Signal[bool]
	// Unread names the computers whose turns are missing because they do not answer.
	Unread *core.Signal[[]string]
	// asked numbers the reads, so a late answer to an older one is dropped. UI thread only.
	asked int
	// answers are what the computers said about the period of answered days, by usageSource.ID, so reading it again does not count up from nothing.
	answers  map[string]protocol.UsageHistory
	answered int
}

func newUsageHistoryState(cx *core.Scope, app *AppState) *UsageHistoryState {
	return &UsageHistoryState{
		app:         app,
		answers:     map[string]protocol.UsageHistory{},
		Days:        core.NewSignal(cx, 30),
		By:          core.NewSignal(cx, UsageByModel),
		View:        core.NewSignal(cx, (*UsageHistoryView)(nil)),
		Err:         core.NewSignal(cx, ""),
		NeedsUpdate: core.NewSignal(cx, false),
		Unread:      core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
	}
}

// Refresh reads the period again, on every computer that the usage page is about. The view fills as they answer.
func (u *UsageHistoryState) Refresh() {
	sources, silent := u.app.usageSources(u.app.Resources.Fleet.Host.GetUntracked())
	if len(sources) == 0 {
		return
	}
	u.asked++
	asked, days, cl := u.asked, u.Days.GetUntracked(), u.app.Client()
	months := days == UsageAllTime
	var starts []time.Time
	if months {
		starts = protocol.UsageHistoryMonths(time.Now())
	} else {
		starts = protocol.UsageHistoryDays(time.Now(), days)
	}
	if u.answered != days {
		u.answered, u.answers = days, map[string]protocol.UsageHistory{}
	}
	waiting := len(sources)
	for _, src := range sources {
		go func() {
			var history protocol.UsageHistory
			err := src.call(15*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
				history, err = cl.UsageHistory(ctx, starts)
				return err
			})
			u.app.Scope.Post(func() {
				if asked != u.asked || u.app.Client() != cl {
					return
				}
				waiting--
				if err != nil {
					silent = append(silent, src.Name)
					delete(u.answers, src.ID)
				} else {
					u.answers[src.ID] = history
				}
				alone := waiting == 0 && len(u.answers) == 0
				u.NeedsUpdate.Set(alone && protocol.IsUnsupportedRPCError(err))
				if alone && !protocol.IsUnsupportedRPCError(err) {
					u.Err.Set(err.Error())
				} else {
					u.Err.Set("")
				}
				if len(u.answers) > 0 {
					all := joinHistories(u.answers)
					shown := starts
					if months {
						shown = monthsSince(starts, all.Since)
					}
					u.View.Set(&UsageHistoryView{Starts: shown, Months: months, History: all})
				}
				if waiting == 0 {
					if alone {
						silent = nil
					}
					u.Unread.Set(silent)
				}
			})
		}()
	}
}

// joinHistories is what several computers used together: the rows of all of them, back to the first turn of any.
func joinHistories(of map[string]protocol.UsageHistory) protocol.UsageHistory {
	var out protocol.UsageHistory
	for _, id := range slices.Sorted(maps.Keys(of)) {
		h := of[id]
		out.Rows = append(out.Rows, h.Rows...)
		if h.Since != nil && (out.Since == nil || h.Since.Before(*out.Since)) {
			out.Since = h.Since
		}
	}
	return out
}

// clear forgets what was read, for another choice of computers.
func (u *UsageHistoryState) clear() {
	u.asked++
	u.answers = map[string]protocol.UsageHistory{}
	u.View.Set(nil)
	u.Err.Set("")
	u.NeedsUpdate.Set(false)
	u.Unread.Set(nil)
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
