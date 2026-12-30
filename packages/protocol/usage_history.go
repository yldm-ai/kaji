package protocol

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	MsgUsageHistoryReq  = "usage.history.request"
	MsgUsageHistoryResp = "usage.history.response"
)

// MaxUsageHistoryPeriods bounds the periods of one UsageHistoryRequest: a year of days and some room.
const MaxUsageHistoryPeriods = 400

// UsageHistoryRequest asks what the daemon's sessions used in each period. Starts are the beginnings of the periods, oldest first; each ends where the next begins, and the last goes on until now. The client works them out, as only it knows where its user's days begin.
type UsageHistoryRequest struct {
	Starts []time.Time `json:"starts"`
}

// Validate reports why the daemon cannot answer r.
func (r UsageHistoryRequest) Validate() error {
	if len(r.Starts) == 0 || len(r.Starts) > MaxUsageHistoryPeriods {
		return errors.New("usage history needs between 1 and 400 periods")
	}
	for i, at := range r.Starts[1:] {
		if !at.After(r.Starts[i]) {
			return errors.New("the periods of a usage history must be in order")
		}
	}
	return nil
}

// UsageHistoryRow is what the turns of one provider, model, project and workdir used in the period that begins at Start. The token counts are those of SessionUsage.
type UsageHistoryRow struct {
	Start    time.Time `json:"start"`
	Provider string    `json:"provider"`
	Model    string    `json:"model,omitempty"`
	// ProjectID and Project are empty for sessions outside a project. Project is the project's name when the turn ended, so it outlives the project.
	ProjectID string `json:"projectId,omitempty"`
	Project   string `json:"project,omitempty"`
	// Workdir is the session's working directory when the turn ended, if recorded.
	Workdir string `json:"workdir,omitempty"`
	// ServerID and ServerName optionally identify the host that recorded this row when aggregating across a fleet.
	ServerID          string  `json:"serverId,omitempty"`
	ServerName        string  `json:"serverName,omitempty"`
	Turns             int     `json:"turns"`
	InputTokens       int64   `json:"inputTokens,omitempty"`
	CachedInputTokens int64   `json:"cachedInputTokens,omitempty"`
	OutputTokens      int64   `json:"outputTokens,omitempty"`
	CostUSD           float64 `json:"costUsd,omitempty"`
	// CostUnknown says that CostUSD leaves out some of the turns, as nobody knows what they cost.
	CostUnknown bool `json:"costUnknown,omitempty"`
}

// UsageHistory answers a UsageHistoryRequest with the rows of every period that has any, oldest first. Since is when the daemon recorded its first turn, nil before that.
type UsageHistory struct {
	Rows  []UsageHistoryRow `json:"rows"`
	Since *time.Time        `json:"since,omitempty"`
}

// UsageHistoryHours returns the beginnings of the last n hours in now's time zone, this hour included, oldest first.
func UsageHistoryHours(now time.Time, n int) []time.Time {
	y, m, d := now.Date()
	base := time.Date(y, m, d, now.Hour(), 0, 0, 0, now.Location())
	starts := make([]time.Time, n)
	for i := range starts {
		starts[i] = base.Add(time.Duration(i-n+1) * time.Hour)
	}
	return starts
}

// UsageHistoryDays are the midnights in now's time zone that begin the last n days, today included, oldest first.
func UsageHistoryDays(now time.Time, n int) []time.Time {
	y, m, d := now.Date()
	starts := make([]time.Time, n)
	for i := range starts {
		starts[i] = time.Date(y, m, d-n+1+i, 0, 0, 0, 0, now.Location())
	}
	return starts
}

// UsageHistoryRange returns daily midnights covering [from, to] inclusive in from's time zone. One period of a request stays free for what came after the range.
func UsageHistoryRange(from, to time.Time) ([]time.Time, error) {
	loc := from.Location()
	fy, fm, fd := from.Date()
	ty, tm, td := to.In(loc).Date()
	start := time.Date(fy, fm, fd, 0, 0, 0, 0, loc)
	end := time.Date(ty, tm, td, 0, 0, 0, 0, loc)
	if end.Before(start) {
		return nil, errors.New("end date must be on or after start date")
	}
	var starts []time.Time
	for cur := start; !cur.After(end); cur = cur.AddDate(0, 0, 1) {
		starts = append(starts, cur)
		if len(starts) >= MaxUsageHistoryPeriods {
			return nil, errors.New("date range exceeds maximum 399 days")
		}
	}
	return starts, nil
}

// usageHistoryMonths is how far back UsageHistoryMonths reaches: ten years, longer than any daemon has recorded.
const usageHistoryMonths = 120

// UsageHistoryMonths are the periods for all that was ever recorded: the beginnings of the months in now's time zone, this one included, oldest first.
func UsageHistoryMonths(now time.Time) []time.Time {
	y, m, _ := now.Date()
	starts := make([]time.Time, usageHistoryMonths)
	for i := range starts {
		starts[i] = time.Date(y, m-usageHistoryMonths+1+time.Month(i), 1, 0, 0, 0, 0, now.Location())
	}
	return starts
}

// UsageHistoryFilter narrows UsageHistory rows by provider, model, project, workdir, and/or server.
// Empty fields match every row.
type UsageHistoryFilter struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Project  string `json:"project,omitempty"`
	Workdir  string `json:"workdir,omitempty"`
	Server   string `json:"server,omitempty"`
}

// Empty reports whether f imposes no filter criteria.
func (f UsageHistoryFilter) Empty() bool {
	return f.Provider == "" && f.Model == "" && f.Project == "" && f.Workdir == "" && f.Server == ""
}

// Match reports whether r satisfies every non-empty criterion in f.
func (f UsageHistoryFilter) Match(r UsageHistoryRow) bool {
	if f.Provider != "" && !strings.EqualFold(r.Provider, f.Provider) {
		return false
	}
	if f.Model != "" {
		if prov, mod, ok := strings.Cut(f.Model, "\x00"); ok {
			if !strings.EqualFold(r.Provider, prov) || !strings.EqualFold(r.Model, mod) {
				return false
			}
		} else {
			full := r.Provider + "/" + cmp.Or(r.Model, "default")
			if !strings.EqualFold(r.Model, f.Model) && !strings.EqualFold(cmp.Or(r.Model, "default"), f.Model) && !strings.EqualFold(full, f.Model) {
				return false
			}
		}
	}
	if f.Project != "" && r.ProjectID != f.Project && !strings.EqualFold(r.Project, f.Project) {
		return false
	}
	if f.Workdir != "" && r.Workdir != f.Workdir {
		return false
	}
	if f.Server != "" && r.ServerID != f.Server && !strings.EqualFold(r.ServerName, f.Server) {
		return false
	}
	return true
}

// Filter returns a UsageHistory containing only rows matching f, preserving Since.
func (h UsageHistory) Filter(f UsageHistoryFilter) UsageHistory {
	if f.Empty() {
		return h
	}
	rows := make([]UsageHistoryRow, 0, len(h.Rows))
	for _, r := range h.Rows {
		if f.Match(r) {
			rows = append(rows, r)
		}
	}
	return UsageHistory{Rows: rows, Since: h.Since}
}

// UsageTotal sums the rows of a UsageHistory that share Key.
type UsageTotal struct {
	Key               string  `json:"key"`
	Turns             int     `json:"turns"`
	InputTokens       int64   `json:"inputTokens"`
	CachedInputTokens int64   `json:"cachedInputTokens"`
	OutputTokens      int64   `json:"outputTokens"`
	CostUSD           float64 `json:"costUsd"`
	CostUnknown       bool    `json:"costUnknown,omitempty"`
}

// Tokens are the tokens the model read afresh and wrote.
func (t UsageTotal) Tokens() int64 { return t.InputTokens + t.OutputTokens }

// Add counts r toward t.
func (t *UsageTotal) Add(r UsageHistoryRow) {
	t.Turns += r.Turns
	t.InputTokens += r.InputTokens
	t.CachedInputTokens += r.CachedInputTokens
	t.OutputTokens += r.OutputTokens
	t.CostUSD += r.CostUSD
	t.CostUnknown = t.CostUnknown || r.CostUnknown
}

// Totals sums the rows by key, in the order the keys first appear.
func (h UsageHistory) Totals(key func(UsageHistoryRow) string) []UsageTotal {
	totals := []UsageTotal{}
	index := map[string]int{}
	for _, r := range h.Rows {
		k := key(r)
		i, ok := index[k]
		if !ok {
			i = len(totals)
			index[k] = i
			totals = append(totals, UsageTotal{Key: k})
		}
		totals[i].Add(r)
	}
	return totals
}

// SortUsageTotals puts the most tokens first, then the higher cost.
func SortUsageTotals(totals []UsageTotal) {
	slices.SortStableFunc(totals, func(a, b UsageTotal) int {
		return cmp.Or(cmp.Compare(b.Tokens(), a.Tokens()), cmp.Compare(b.CostUSD, a.CostUSD))
	})
}

// SortUsageTotalsByCost puts the highest recorded spend first, then the most tokens.
func SortUsageTotalsByCost(totals []UsageTotal) {
	slices.SortStableFunc(totals, func(a, b UsageTotal) int {
		return cmp.Or(cmp.Compare(b.CostUSD, a.CostUSD), cmp.Compare(b.Tokens(), a.Tokens()))
	})
}
