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

type dayKeyEntry struct {
	code uint32
	str  string
}

var (
	dayKeyCache       [64]atomic.Pointer[dayKeyEntry]
	usageTableBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 2048)
			return &b
		},
	}
)

func formatLocalDateOnly(t time.Time) string {
	local := t.Local()
	y, m, d := local.Date()
	if y < 0 || y > 9999 {
		return local.Format(time.DateOnly)
	}
	code := uint32(y*372 + int(m)*31 + d)
	slot := &dayKeyCache[code&63]
	if e := slot.Load(); e != nil && e.code == code {
		return e.str
	}
	var buf [16]byte
	s := string(local.AppendFormat(buf[:0], time.DateOnly))
	slot.Store(&dayKeyEntry{code: code, str: s})
	return s
}

// usageHistoryKeys name the groups of kaji usage history --by.
var usageHistoryKeys = map[string]func(protocol.UsageHistoryRow) string{
	"day":      func(r protocol.UsageHistoryRow) string { return formatLocalDateOnly(r.Start) },
	"month":    func(r protocol.UsageHistoryRow) string { return formatLocalDateOnly(r.Start)[:len("2006-01")] },
	"provider": func(r protocol.UsageHistoryRow) string { return r.Provider },
	"model":    func(r protocol.UsageHistoryRow) string { return r.Provider + "/" + cmp.Or(r.Model, "default") },
	"project":  func(r protocol.UsageHistoryRow) string { return cmp.Or(r.Project, r.ProjectID, "-") },
}

func newUsageHistoryCmd() *cobra.Command {
	var days int
	var all bool
	var by string
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show the tokens and spend of past turns by day, month, provider, model or project",
		Long:  "Show the tokens and spend of the turns that ended in the last days, today included, or with --all of every recorded turn, by day, month, provider, model or project. Input leaves out what the model read from its cache, which has a column of its own. Deleted sessions stay counted.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			key := usageHistoryKeys[by]
			if key == nil {
				return fmt.Errorf("--by takes day, month, provider, model or project, not %q", by)
			}
			if all && by == "day" {
				if cmd.Flags().Changed("by") {
					return errors.New("--all counts by month, not by day: use --by month")
				}
				by, key = "month", usageHistoryKeys["month"]
			}
			if days < 1 || days > protocol.MaxUsageHistoryPeriods {
				return fmt.Errorf("--days takes 1 to %d", protocol.MaxUsageHistoryPeriods)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			starts := protocol.UsageHistoryDays(time.Now(), days)
			if all {
				starts = protocol.UsageHistoryMonths(time.Now())
			}
			history, err := cl.UsageHistory(ctx, starts)
			if err != nil {
				return err
			}
			rows := history.Totals(key)
			if by != "day" && by != "month" {
				protocol.SortUsageTotals(rows)
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.Key
			}
			cmdutil.PrintOutputIDs(rows, ids, func() { writeUsageHistory(os.Stdout, rows, by, history.Since) })
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 30, "Number of days, today included")
	cmd.Flags().BoolVar(&all, "all", false, "Count every recorded turn")
	cmd.MarkFlagsMutuallyExclusive("all", "days")
	cmd.Flags().StringVar(&by, "by", "day", "Group by day, month, provider, model or project")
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
