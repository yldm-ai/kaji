//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type localIntervalEntry struct {
	startUnix int64
	endUnix   int64
	loc       *time.Location
	code      uint32
	str       string
}

var (
	dayKeyCache       [64]atomic.Pointer[localIntervalEntry]
	lastDayInterval   atomic.Pointer[localIntervalEntry]
	hourKeyCache      [64]atomic.Pointer[localIntervalEntry]
	lastHourInterval  atomic.Pointer[localIntervalEntry]
	usageTableBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 2048)
			return &b
		},
	}
)

func localIntervalBounds(local time.Time, spanSec int64) (int64, int64) {
	u := local.Unix()
	_, off := local.Zone()
	localSec := u + int64(off)
	rem := localSec % spanSec
	if rem < 0 {
		rem += spanSec
	}
	start := u - rem
	end := start + spanSec
	zStart, zEnd := local.ZoneBounds()
	if !zStart.IsZero() {
		if zs := zStart.Unix(); zs > start {
			start = zs
		}
	}
	if !zEnd.IsZero() {
		if ze := zEnd.Unix(); ze < end {
			end = ze
		}
	}
	return start, end
}

func formatLocalDateOnly(t time.Time) string {
	loc := time.Local
	u := t.Unix()
	if e := lastDayInterval.Load(); e != nil && e.loc == loc && u >= e.startUnix && u < e.endUnix {
		return e.str
	}
	local := t.In(loc)
	y, m, d := local.Date()
	if y < 0 || y > 9999 {
		return local.Format(time.DateOnly)
	}
	code := uint32(y*372 + int(m)*31 + d)
	slot := &dayKeyCache[code&63]
	if e := slot.Load(); e != nil && e.code == code && e.loc == loc && u >= e.startUnix && u < e.endUnix {
		lastDayInterval.Store(e)
		return e.str
	}
	var buf [16]byte
	s := string(local.AppendFormat(buf[:0], time.DateOnly))
	start, end := localIntervalBounds(local, 86400)
	e := &localIntervalEntry{startUnix: start, endUnix: end, loc: loc, code: code, str: s}
	slot.Store(e)
	if u >= start && u < end {
		lastDayInterval.Store(e)
	}
	return s
}

func formatLocalHourOnly(t time.Time) string {
	loc := time.Local
	u := t.Unix()
	if e := lastHourInterval.Load(); e != nil && e.loc == loc && u >= e.startUnix && u < e.endUnix {
		return e.str
	}
	local := t.In(loc)
	y, m, d := local.Date()
	if y < 0 || y > 9999 {
		return local.Format("2006-01-02 15:00")
	}
	h := local.Hour()
	code := uint32((y*372+int(m)*31+d)*24 + h)
	slot := &hourKeyCache[code&63]
	if e := slot.Load(); e != nil && e.code == code && e.loc == loc && u >= e.startUnix && u < e.endUnix {
		lastHourInterval.Store(e)
		return e.str
	}
	var buf [20]byte
	s := string(local.AppendFormat(buf[:0], "2006-01-02 15:00"))
	start, end := localIntervalBounds(local, 3600)
	e := &localIntervalEntry{startUnix: start, endUnix: end, loc: loc, code: code, str: s}
	slot.Store(e)
	if u >= start && u < end {
		lastHourInterval.Store(e)
	}
	return s
}

// usageHistoryKeys name the groups of kaji usage history --by.
var usageHistoryKeys = map[string]func(protocol.UsageHistoryRow) string{
	"hour":     func(r protocol.UsageHistoryRow) string { return formatLocalHourOnly(r.Start) },
	"day":      func(r protocol.UsageHistoryRow) string { return formatLocalDateOnly(r.Start) },
	"month":    func(r protocol.UsageHistoryRow) string { return formatLocalDateOnly(r.Start)[:len("2006-01")] },
	"provider": func(r protocol.UsageHistoryRow) string { return r.Provider },
	"model":    func(r protocol.UsageHistoryRow) string { return r.Provider + "/" + cmp.Or(r.Model, "default") },
	"project":  func(r protocol.UsageHistoryRow) string { return cmp.Or(r.Project, r.ProjectID, "-") },
	"workdir":  func(r protocol.UsageHistoryRow) string { return cmp.Or(r.Workdir, "-") },
	"server":   func(r protocol.UsageHistoryRow) string { return cmp.Or(r.ServerName, r.ServerID, "-") },
}

func newUsageHistoryCmd() *cobra.Command {
	var days, hours int
	var all bool
	var fromStr, toStr string
	var by, sortBy string
	var filter protocol.UsageHistoryFilter
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show the tokens and spend of past turns with time, provider, model, project, and workdir filters",
		Long:  "Show the tokens and spend of recorded turns over the last days, hours (--hours), custom date range (--from/--to), or every recorded turn (--all), grouped by hour, day, month, provider, model, project, workdir or server, and filtered by provider, model, project or workdir. Input leaves out what the model read from its cache, which has a column of its own. Deleted sessions stay counted.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			key := usageHistoryKeys[by]
			if key == nil {
				return fmt.Errorf("--by takes hour, day, month, provider, model, project, workdir or server, not %q", by)
			}
			if sortBy != "tokens" && sortBy != "cost" {
				return fmt.Errorf("--sort takes tokens or cost, not %q", sortBy)
			}
			if all && by == "day" {
				if cmd.Flags().Changed("by") {
					return errors.New("--all counts by month, not by day: use --by month")
				}
				by, key = "month", usageHistoryKeys["month"]
			}
			hourly := cmd.Flags().Changed("hours")
			if hourly && by == "day" && !cmd.Flags().Changed("by") {
				by, key = "hour", usageHistoryKeys["hour"]
			}
			// The rows of the other periods begin with a day or a month, so all of it would stand under its first hour.
			if by == "hour" && !hourly {
				return errors.New("--by hour needs --hours, such as --hours 24")
			}
			var starts []time.Time
			var err error
			ask := (*client.Client).UsageHistory
			switch {
			case all:
				starts = protocol.UsageHistoryMonths(time.Now())
			case hourly:
				if hours < 1 || hours > protocol.MaxUsageHistoryPeriods {
					return fmt.Errorf("--hours takes 1 to %d", protocol.MaxUsageHistoryPeriods)
				}
				starts = protocol.UsageHistoryHours(time.Now(), hours)
			case fromStr != "" || toStr != "":
				to := time.Now()
				if toStr != "" {
					to, err = time.ParseInLocation(time.DateOnly, toStr, time.Local)
					if err != nil {
						return fmt.Errorf("invalid --to date %q (want YYYY-MM-DD)", toStr)
					}
				}
				from := to.AddDate(0, 0, -29)
				if fromStr != "" {
					from, err = time.ParseInLocation(time.DateOnly, fromStr, time.Local)
					if err != nil {
						return fmt.Errorf("invalid --from date %q (want YYYY-MM-DD)", fromStr)
					}
				}
				ask = (*client.Client).UsageHistoryRange
				starts, err = protocol.UsageHistoryRange(from, to)
				if err != nil {
					return err
				}
			default:
				if days < 1 || days > protocol.MaxUsageHistoryPeriods {
					return fmt.Errorf("--days takes 1 to %d", protocol.MaxUsageHistoryPeriods)
				}
				starts = protocol.UsageHistoryDays(time.Now(), days)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			history, err := ask(cl, ctx, starts)
			if err != nil {
				return err
			}
			filtered := history.Filter(filter)
			rows := filtered.Totals(key)
			if by != "hour" && by != "day" && by != "month" {
				if sortBy == "cost" {
					protocol.SortUsageTotalsByCost(rows)
				} else {
					protocol.SortUsageTotals(rows)
				}
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.Key
			}
			cmdutil.PrintOutputIDs(rows, ids, func() { writeUsageHistory(os.Stdout, rows, by, filtered.Since) })
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 30, "Number of days, today included")
	cmd.Flags().IntVar(&hours, "hours", 0, "Number of recent hours, this hour included (e.g. 24)")
	cmd.Flags().StringVar(&fromStr, "from", "", "Start date YYYY-MM-DD (inclusive, default 29 days before --to)")
	cmd.Flags().StringVar(&toStr, "to", "", "End date YYYY-MM-DD (inclusive, default today)")
	cmd.Flags().BoolVar(&all, "all", false, "Count every recorded turn")
	cmd.MarkFlagsMutuallyExclusive("all", "days")
	cmd.MarkFlagsMutuallyExclusive("all", "hours")
	cmd.MarkFlagsMutuallyExclusive("days", "hours")
	for _, bound := range []string{"from", "to"} {
		cmd.MarkFlagsMutuallyExclusive("all", bound)
		cmd.MarkFlagsMutuallyExclusive("hours", bound)
		cmd.MarkFlagsMutuallyExclusive("days", bound)
	}
	cmd.Flags().StringVar(&by, "by", "day", "Group by hour (with --hours), day, month, provider, model, project, workdir or server")
	cmd.Flags().StringVar(&sortBy, "sort", "tokens", "Sort non-time groups by tokens or cost")
	cmd.Flags().StringVar(&filter.Provider, "provider", "", "Filter to one provider")
	cmd.Flags().StringVar(&filter.Model, "model", "", "Filter to one model (or provider/model)")
	cmd.Flags().StringVar(&filter.Project, "project", "", "Filter to one project ID or name")
	cmd.Flags().StringVar(&filter.Workdir, "workdir", "", "Filter to one working directory")
	cmdutil.AddOnFlag(cmd)
	return cmd
}

const usageSpaces = "                                                                "

func appendUsageSpaces(dst []byte, n int) []byte {
	for n > len(usageSpaces) {
		dst = append(dst, usageSpaces...)
		n -= len(usageSpaces)
	}
	if n > 0 {
		dst = append(dst, usageSpaces[:n]...)
	}
	return dst
}

func int64Digits(v int64) int {
	n := 1
	if v < 0 {
		n++
		if v == -1<<63 {
			return 20
		}
		v = -v
	}
	for v >= 10 {
		v /= 10
		n++
	}
	return n
}

// appendCost writes a cost, with a plus sign when it leaves out turns whose cost is not known.
func appendCost(dst []byte, costUSD float64, unknown bool) []byte {
	if costUSD <= 0 {
		if unknown {
			return append(dst, "unknown"...)
		}
		return append(dst, '-')
	}
	dst = append(dst, '$')
	dst = strconv.AppendFloat(dst, costUSD, 'f', 2, 64)
	if unknown {
		dst = append(dst, '+')
	}
	return dst
}

func usageHistoryHeader(by string) string {
	switch by {
	case "hour":
		return "HOUR"
	case "day":
		return "DAY"
	case "month":
		return "MONTH"
	case "provider":
		return "PROVIDER"
	case "model":
		return "MODEL"
	case "project":
		return "PROJECT"
	case "workdir":
		return "WORKDIR"
	case "server":
		return "SERVER"
	default:
		return strings.ToUpper(by)
	}
}

func writeUsageHistory(w io.Writer, groups []protocol.UsageTotal, by string, since *time.Time) {
	if since == nil {
		_, _ = io.WriteString(w, "No turn has been recorded yet.\n")
		return
	}
	if len(groups) == 0 {
		_, _ = io.WriteString(w, "No turn ended in these days.\n")
		return
	}
	headers := [6]string{usageHistoryHeader(by), "TURNS", "INPUT", "CACHED", "OUTPUT", "COST"}
	widths := [6]int{0: len("total"), 5: len("-")}
	if !cmdutil.FlagNoHeaders {
		for i, h := range headers {
			widths[i] = max(widths[i], len(h))
		}
	}

	total := protocol.UsageTotal{Key: "total"}
	var keyWidthsBuf [64]int
	var keyWidths []int
	if len(groups) <= len(keyWidthsBuf) {
		keyWidths = keyWidthsBuf[:len(groups)]
	} else {
		keyWidths = make([]int, len(groups))
	}
	var costScratch [32]byte
	for i := range groups {
		g := &groups[i]
		total.Turns += g.Turns
		total.InputTokens += g.InputTokens
		total.CachedInputTokens += g.CachedInputTokens
		total.OutputTokens += g.OutputTokens
		total.CostUSD += g.CostUSD
		total.CostUnknown = total.CostUnknown || g.CostUnknown
		kw := cmdutil.Columns(g.Key)
		keyWidths[i] = kw
		if kw > widths[0] {
			widths[0] = kw
		}
		if l := int64Digits(int64(g.Turns)); l > widths[1] {
			widths[1] = l
		}
		if l := int64Digits(g.InputTokens); l > widths[2] {
			widths[2] = l
		}
		if l := int64Digits(g.CachedInputTokens); l > widths[3] {
			widths[3] = l
		}
		if l := int64Digits(g.OutputTokens); l > widths[4] {
			widths[4] = l
		}
		if l := len(appendCost(costScratch[:0], g.CostUSD, g.CostUnknown)); l > widths[5] {
			widths[5] = l
		}
	}
	if l := int64Digits(int64(total.Turns)); l > widths[1] {
		widths[1] = l
	}
	if l := int64Digits(total.InputTokens); l > widths[2] {
		widths[2] = l
	}
	if l := int64Digits(total.CachedInputTokens); l > widths[3] {
		widths[3] = l
	}
	if l := int64Digits(total.OutputTokens); l > widths[4] {
		widths[4] = l
	}
	if l := len(appendCost(costScratch[:0], total.CostUSD, total.CostUnknown)); l > widths[5] {
		widths[5] = l
	}
	for i := range widths {
		widths[i] += 2 // tabwriter padding = 2
	}

	bp := usageTableBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	rowWidth := widths[0] + widths[1] + widths[2] + widths[3] + widths[4] + widths[5] + 1
	est := (len(groups)+2)*rowWidth + 40
	if cap(buf) < est {
		buf = make([]byte, 0, est)
	}
	writeCellStr := func(col int, s string, w int) {
		buf = appendUsageSpaces(buf, widths[col]-w)
		buf = append(buf, s...)
	}
	writeCellInt := func(col int, v int64) {
		var tmp [24]byte
		d := strconv.AppendInt(tmp[:0], v, 10)
		buf = appendUsageSpaces(buf, widths[col]-len(d))
		buf = append(buf, d...)
	}
	if !cmdutil.FlagNoHeaders {
		for i, h := range headers {
			writeCellStr(i, h, len(h))
		}
		buf = append(buf, '\n')
	}

	writeRow := func(g *protocol.UsageTotal, keyWidth int) {
		writeCellStr(0, g.Key, keyWidth)
		writeCellInt(1, int64(g.Turns))
		writeCellInt(2, g.InputTokens)
		writeCellInt(3, g.CachedInputTokens)
		writeCellInt(4, g.OutputTokens)
		c := appendCost(costScratch[:0], g.CostUSD, g.CostUnknown)
		buf = appendUsageSpaces(buf, widths[5]-len(c))
		buf = append(buf, c...)
		buf = append(buf, '\n')
	}
	for i := range groups {
		writeRow(&groups[i], keyWidths[i])
	}
	writeRow(&total, len(total.Key))
	buf = append(buf, "Recorded since "...)
	buf = append(buf, formatLocalDateOnly(*since)...)
	buf = append(buf, ".\n"...)
	if total.CostUnknown {
		buf = append(buf, "A cost with + or unknown leaves out turns whose cost is not known.\n"...)
	}
	_, _ = w.Write(buf)
	if cap(buf) <= 64*1024 {
		*bp = buf[:0]
		usageTableBufPool.Put(bp)
	}
}
