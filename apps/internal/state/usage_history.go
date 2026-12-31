package state

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the rows of the Usage window's History tab stand for.
const (
	UsageByModel    = "model"
	UsageByProject  = "project"
	UsageByProvider = "provider"
	UsageByServer   = "server"
	UsageByWorkdir  = "workdir"
)

// Special period lengths of UsageHistoryState.Days.
const (
	// UsageAllTime begins with the first recorded turn, grouped by month.
	UsageAllTime = 0
	// UsageLast24Hours shows the last 24 hours, grouped by hour.
	UsageLast24Hours = -24
	// UsageCustomRange uses FromDate..ToDate inclusive, grouped by day.
	UsageCustomRange = -1
)

// UsageMetric selects whether charts, calendar intensity, and breakdown sorting emphasize tokens or cost.
const (
	UsageMetricTokens = "tokens"
	UsageMetricCost   = "cost"
)

// UsageHistoryView is what the History tab last read: the usage of the hours, days, or months that begin at Starts.
type UsageHistoryView struct {
	Starts  []time.Time
	Months  bool
	Hourly  bool
	History protocol.UsageHistory
}

// UsageHistoryState holds the History tab of the Usage window, for the computers that UsageFleet.Host stands for.
type UsageHistoryState struct {
	app *AppState
	// Days is the length of the period, today included, or UsageAllTime / UsageLast24Hours / UsageCustomRange, and By what its rows stand for.
	Days *core.Signal[int]
	By   *core.Signal[string]
	// Metric selects UsageMetricTokens or UsageMetricCost for chart scaling and table sorting.
	Metric *core.Signal[string]
	// Composable facet filters applied client-side to loaded rows; empty means all.
	Provider *core.Signal[string]
	Model    *core.Signal[string]
	Workdir  *core.Signal[string]
	// Custom date range bounds (YYYY-MM-DD) used when Days == UsageCustomRange.
	FromDate *core.Signal[string]
	ToDate   *core.Signal[string]
	// View is nil until the first answer. Err says why the last read failed; NeedsUpdate that the host's daemon keeps no history yet.
	View        *core.Signal[*UsageHistoryView]
	Err         *core.Signal[string]
	NeedsUpdate *core.Signal[bool]
	// Unread names the computers whose turns are missing because they do not answer.
	Unread *core.Signal[[]string]
	// asked numbers the reads, so a late answer to an older one is dropped. UI thread only.
	asked int
	// answers are what the computers said about the period of answeredKey, by usageSource.ID, so reading it again does not count up from nothing.
	answers     map[string]protocol.UsageHistory
	sourceNames map[string]string
	answeredKey string
}

func newUsageHistoryState(cx *core.Scope, app *AppState) *UsageHistoryState {
	return &UsageHistoryState{
		app:         app,
		answers:     map[string]protocol.UsageHistory{},
		sourceNames: map[string]string{},
		Days:        core.NewSignal(cx, 30),
		By:          core.NewSignal(cx, UsageByModel),
		Metric:      core.NewSignal(cx, UsageMetricTokens),
		Provider:    core.NewSignal(cx, ""),
		Model:       core.NewSignal(cx, ""),
		Workdir:     core.NewSignal(cx, ""),
		FromDate:    core.NewSignal(cx, ""),
		ToDate:      core.NewSignal(cx, ""),
		View:        core.NewSignal(cx, (*UsageHistoryView)(nil)),
		Err:         core.NewSignal(cx, ""),
		NeedsUpdate: core.NewSignal(cx, false),
		Unread:      core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
	}
}

// Filter returns the active composable filter criteria (tracked).
func (u *UsageHistoryState) Filter() protocol.UsageHistoryFilter {
	return protocol.UsageHistoryFilter{
		Provider: u.Provider.Get(),
		Model:    u.Model.Get(),
		Workdir:  u.Workdir.Get(),
	}
}

// HasFilters reports whether any facet filter is active (tracked).
func (u *UsageHistoryState) HasFilters() bool {
	return !u.Filter().Empty()
}

// ClearFilters resets provider, model, and workdir filters.
func (u *UsageHistoryState) ClearFilters() {
	u.Provider.Set("")
	u.Model.Set("")
	u.Workdir.Set("")
}

// SetProvider selects a provider filter and clears an incompatible model selection.
func (u *UsageHistoryState) SetProvider(provider string) {
	u.Provider.Set(provider)
	if provider != "" {
		if m := u.Model.GetUntracked(); m != "" {
			if p, _, ok := strings.Cut(m, "\x00"); ok && !strings.EqualFold(p, provider) {
				u.Model.Set("")
			}
		}
	}
}

// FilteredView returns View narrowed by the active facet filters (tracked).
func (u *UsageHistoryState) FilteredView() *UsageHistoryView {
	v := u.View.Get()
	if v == nil {
		return nil
	}
	f := u.Filter()
	if f.Empty() {
		return v
	}
	return &UsageHistoryView{
		Starts:  v.Starts,
		Months:  v.Months,
		Hourly:  v.Hourly,
		History: v.History.Filter(f),
	}
}

// Providers returns the sorted distinct providers present in the loaded history (tracked).
func (u *UsageHistoryState) Providers() []string {
	v := u.View.Get()
	if v == nil {
		return nil
	}
	seen := map[string]struct{}{}
	for i := range v.History.Rows {
		if p := v.History.Rows[i].Provider; p != "" {
			seen[p] = struct{}{}
		}
	}
	out := slices.Sorted(maps.Keys(seen))
	if cur := u.Provider.Get(); cur != "" && !slices.Contains(out, cur) {
		out = append(out, cur)
		slices.Sort(out)
	}
	return out
}

// Models returns the sorted distinct provider\x00model keys in the loaded history, narrowed by Provider if set (tracked).
func (u *UsageHistoryState) Models() []string {
	v := u.View.Get()
	if v == nil {
		return nil
	}
	prov := u.Provider.Get()
	seen := map[string]struct{}{}
	for i := range v.History.Rows {
		r := &v.History.Rows[i]
		if prov != "" && !strings.EqualFold(r.Provider, prov) {
			continue
		}
		seen[r.Provider+"\x00"+r.Model] = struct{}{}
	}
	out := slices.Sorted(maps.Keys(seen))
	if cur := u.Model.Get(); cur != "" && !slices.Contains(out, cur) {
		out = append(out, cur)
		slices.Sort(out)
	}
	return out
}

// Workdirs returns the sorted distinct non-empty working directories in the loaded history (tracked).
func (u *UsageHistoryState) Workdirs() []string {
	v := u.View.Get()
	if v == nil {
		return nil
	}
	f := protocol.UsageHistoryFilter{
		Provider: u.Provider.Get(),
		Model:    u.Model.Get(),
	}
	seen := map[string]struct{}{}
	for i := range v.History.Rows {
		r := &v.History.Rows[i]
		if r.Workdir == "" || !f.Match(*r) {
			continue
		}
		seen[r.Workdir] = struct{}{}
	}
	out := slices.Sorted(maps.Keys(seen))
	if cur := u.Workdir.Get(); cur != "" && !slices.Contains(out, cur) {
		out = append(out, cur)
		slices.Sort(out)
	}
	return out
}

// HasMultipleServers reports whether the loaded history spans more than one host (tracked).
func (u *UsageHistoryState) HasMultipleServers() bool {
	v := u.View.Get()
	if v == nil {
		return false
	}
	first := ""
	for i := range v.History.Rows {
		s := cmp.Or(v.History.Rows[i].ServerName, v.History.Rows[i].ServerID)
		if s == "" {
			continue
		}
		if first == "" {
			first = s
		} else if s != first {
			return true
		}
	}
	return false
}

// Refresh reads the period again, on every computer that the usage page is about. The view fills as they answer.
func (u *UsageHistoryState) Refresh() {
	sources, silent := u.app.usageSources(u.app.Resources.Fleet.Host.GetUntracked())
	if len(sources) == 0 {
		return
	}
	u.asked++
	asked, days, cl := u.asked, u.Days.GetUntracked(), u.app.Client()
	fromStr, toStr := strings.TrimSpace(u.FromDate.GetUntracked()), strings.TrimSpace(u.ToDate.GetUntracked())
	months := days == UsageAllTime
	hourly := days == UsageLast24Hours
	var (
		starts []time.Time
		err    error
		key    string
	)
	now := time.Now()
	switch days {
	case UsageAllTime:
		starts = protocol.UsageHistoryMonths(now)
		key = "all"
	case UsageLast24Hours:
		starts = protocol.UsageHistoryHours(now, 24)
		key = "24h"
	case UsageCustomRange:
		from := now.AddDate(0, 0, -6)
		if fromStr != "" {
			from, err = time.ParseInLocation(time.DateOnly, fromStr, time.Local)
		}
		to := now
		if err == nil && toStr != "" {
			to, err = time.ParseInLocation(time.DateOnly, toStr, time.Local)
		}
		if err == nil {
			starts, err = protocol.UsageHistoryRange(from, to)
		}
		if err != nil {
			u.Err.Set(u.app.UserError(err))
			return
		}
		key = "range:" + from.Format(time.DateOnly) + ":" + to.Format(time.DateOnly)
	default:
		starts = protocol.UsageHistoryDays(now, days)
		key = "days:" + strconv.Itoa(days)
	}
	if u.answeredKey != key {
		u.answeredKey = key
		u.answers = map[string]protocol.UsageHistory{}
		u.sourceNames = map[string]string{}
	}
	waiting := len(sources)
	for _, src := range sources {
		u.sourceNames[src.ID] = src.Name
		go func() {
			var history protocol.UsageHistory
			err := src.call(15*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
				if days == UsageCustomRange {
					history, err = cl.UsageHistoryRange(ctx, starts)
				} else {
					history, err = cl.UsageHistory(ctx, starts)
				}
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
					u.Err.Set(u.app.UserError(err))
				} else {
					u.Err.Set("")
				}
				if len(u.answers) > 0 {
					all := joinHistoriesWithNames(u.answers, u.sourceNames)
					shown := starts
					if months {
						shown = monthsSince(starts, all.Since)
					}
					u.View.Set(&UsageHistoryView{Starts: shown, Months: months, Hourly: hourly, History: all})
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
	return joinHistoriesWithNames(of, nil)
}

func joinHistoriesWithNames(of map[string]protocol.UsageHistory, names map[string]string) protocol.UsageHistory {
	var out protocol.UsageHistory
	for _, id := range slices.Sorted(maps.Keys(of)) {
		h := of[id]
		hostName := names[id]
		if id != "" || hostName != "" {
			for _, r := range h.Rows {
				if r.ServerID == "" {
					r.ServerID = id
				}
				if r.ServerName == "" {
					r.ServerName = hostName
				}
				out.Rows = append(out.Rows, r)
			}
		} else {
			out.Rows = append(out.Rows, h.Rows...)
		}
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
	u.sourceNames = map[string]string{}
	u.answeredKey = ""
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

// SetDays shows the last n days, UsageLast24Hours, or everything for UsageAllTime.
func (u *UsageHistoryState) SetDays(n int) {
	u.Days.Set(n)
	u.Refresh()
}

// SetCustomRange shows recorded turns between from and to (YYYY-MM-DD, inclusive).
func (u *UsageHistoryState) SetCustomRange(from, to string) {
	u.FromDate.Set(strings.TrimSpace(from))
	u.ToDate.Set(strings.TrimSpace(to))
	u.Days.Set(UsageCustomRange)
	u.Refresh()
}
