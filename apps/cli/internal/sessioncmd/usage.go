//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewUsageCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show provider quota, token, and spend usage across all sources",
		Long:  "Show provider quota, token, and spend usage across all sources, with each limit's own share and reset time below its provider. When a reading failed, the reason is shown, and the time of the last good one if its limits still apply.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			snaps, err := cl.UsageSnapshot(ctx, refresh)
			if err != nil {
				return err
			}
			providers := make([]string, len(snaps))
			for i, u := range snaps {
				providers[i] = u.Provider
			}
			cmdutil.PrintOutputIDs(snaps, providers, func() { writeUsage(os.Stdout, snaps, time.Now()) })
			return nil
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Bypass cache and fetch fresh usage")
	cmdutil.AddOnFlag(cmd)
	cmd.AddCommand(newUsageHistoryCmd())
	return cmd
}

var usageSnapshotBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

func runeCountFast(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return utf8.RuneCountInString(s)
		}
	}
	return len(s)
}

func appendLeftPadStr(dst []byte, s string, width int) []byte {
	dst = append(dst, s...)
	if pad := width - runeCountFast(s); pad > 0 {
		dst = appendUsageSpaces(dst, pad)
	}
	return dst
}

func appendRightPadBytes(dst, val []byte, width int) []byte {
	if pad := width - len(val); pad > 0 {
		dst = appendUsageSpaces(dst, pad)
	}
	return append(dst, val...)
}

func appendRecordedCost(dst []byte, u *protocol.UsageSnapshot) []byte {
	switch {
	case !u.CostUnknown:
		dst = append(dst, '$')
		return strconv.AppendFloat(dst, u.CostUSD, 'f', 4, 64)
	case u.CostUSD == 0:
		return append(dst, "unknown"...)
	default:
		dst = append(dst, '$')
		dst = strconv.AppendFloat(dst, u.CostUSD, 'f', 4, 64)
		return append(dst, '+')
	}
}

func appendTimeLeft(dst []byte, d time.Duration) []byte {
	mins := int(math.Ceil(d.Minutes()))
	switch days, hours, minutes := mins/(24*60), mins/60%24, mins%60; {
	case days > 0:
		dst = strconv.AppendInt(dst, int64(days), 10)
		dst = append(dst, 'd')
		dst = strconv.AppendInt(dst, int64(hours), 10)
		return append(dst, 'h')
	case hours > 0:
		dst = strconv.AppendInt(dst, int64(hours), 10)
		dst = append(dst, 'h')
		dst = strconv.AppendInt(dst, int64(minutes), 10)
		return append(dst, 'm')
	default:
		dst = strconv.AppendInt(dst, int64(minutes), 10)
		return append(dst, 'm')
	}
}

func writeUsage(w io.Writer, snaps []protocol.UsageSnapshot, now time.Time) {
	bp := usageSnapshotBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	var numScratch [32]byte
	var timeScratch [24]byte
	for i := range snaps {
		u := &snaps[i]
		buf = appendLeftPadStr(buf, u.Label, 14)
		buf = append(buf, ' ')
		buf = appendLeftPadStr(buf, u.Status, 11)
		buf = append(buf, ' ')
		pct := strconv.AppendFloat(numScratch[:0], u.UsedPercent, 'f', 1, 64)
		buf = appendRightPadBytes(buf, pct, 5)
		buf = append(buf, "%  "...)
		buf = appendRecordedCost(buf, u)
		buf = append(buf, "  sessions="...)
		buf = strconv.AppendInt(buf, int64(u.Sessions), 10)
		buf = append(buf, "  "...)
		buf = append(buf, u.Plan...)
		buf = append(buf, '\n')

		kept := false
		for j := range u.Metrics {
			m := &u.Metrics[j]
			if !isUsageWindow(*m) {
				continue
			}
			kept = kept || m.ResetAt != ""
			lineStart := len(buf)
			buf = append(buf, "  "...)
			buf = appendLeftPadStr(buf, m.Label, 24)
			buf = append(buf, ' ')
			if m.ResetAt == "" {
				share := append(strconv.AppendFloat(numScratch[:0], m.UsedPercent, 'f', 1, 64), '%')
				buf = appendRightPadBytes(buf, share, 6)
			} else if at, err := time.Parse(time.RFC3339, m.ResetAt); err != nil {
				share := append(strconv.AppendFloat(numScratch[:0], m.UsedPercent, 'f', 1, 64), '%')
				buf = appendRightPadBytes(buf, share, 6)
				buf = append(buf, "  resets "...)
				buf = append(buf, m.ResetAt...)
			} else if !at.After(now) {
				buf = appendUsageSpaces(buf, 5)
				buf = append(buf, "-  reset at "...)
				buf = at.Local().AppendFormat(buf, "2006-01-02 15:04")
			} else {
				share := append(strconv.AppendFloat(numScratch[:0], m.UsedPercent, 'f', 1, 64), '%')
				buf = appendRightPadBytes(buf, share, 6)
				buf = append(buf, "  resets in "...)
				buf = appendTimeLeft(buf, at.Sub(now))
				buf = append(buf, " ("...)
				buf = at.Local().AppendFormat(buf, "2006-01-02 15:04")
				buf = append(buf, ')')
			}
			for len(buf) > lineStart && buf[len(buf)-1] == ' ' {
				buf = buf[:len(buf)-1]
			}
			buf = append(buf, '\n')
		}
		if u.Error == "" {
			continue
		}
		at := u.FetchedAt.Local().AppendFormat(timeScratch[:0], "2006-01-02 15:04")
		switch {
		case u.Status != "error":
			buf = append(buf, "  "...)
			buf = cmdutil.AppendOneLine(buf, u.Error, 200)
			buf = append(buf, '\n')
		case kept:
			// The daemon keeps the windows of the last good reading, and its time, past a failed one.
			buf = append(buf, "  reading failed: "...)
			buf = cmdutil.AppendOneLine(buf, u.Error, 200)
			buf = append(buf, "; the limits above were read at "...)
			buf = append(buf, at...)
			buf = append(buf, '\n')
		default:
			buf = append(buf, "  reading failed at "...)
			buf = append(buf, at...)
			buf = append(buf, ": "...)
			buf = cmdutil.AppendOneLine(buf, u.Error, 200)
			buf = append(buf, '\n')
		}
	}
	if len(buf) > 0 {
		_, _ = w.Write(buf)
	}
	if cap(buf) <= 64*1024 {
		*bp = buf[:0]
		usageSnapshotBufPool.Put(bp)
	}
}

// recordedCost writes the cost of a source, in the words of the usage history when some of it is not known.
func recordedCost(u protocol.UsageSnapshot) string {
	switch {
	case !u.CostUnknown:
		return fmt.Sprintf("$%.4f", u.CostUSD)
	case u.CostUSD == 0:
		return "unknown"
	}
	return fmt.Sprintf("$%.4f+", u.CostUSD)
}

// isUsageWindow tells a limit with a used share from a counter, such as tokens, and a balance.
func isUsageWindow(m protocol.UsageMetric) bool {
	return m.Unit == "" || m.UsedPercent > 0 || m.ResetAt != "" || m.DurationSeconds > 0
}

// usageReset is a window's used share and when it resets. A share read before the window reset says nothing any more.
func usageReset(m protocol.UsageMetric, now time.Time) (share, reset string) {
	share = fmt.Sprintf("%.1f%%", m.UsedPercent)
	if m.ResetAt == "" {
		return share, ""
	}
	at, err := time.Parse(time.RFC3339, m.ResetAt)
	if err != nil {
		return share, "resets " + m.ResetAt
	}
	local := at.Local().Format("2006-01-02 15:04")
	if !at.After(now) {
		return "-", "reset at " + local
	}
	return share, fmt.Sprintf("resets in %s (%s)", timeLeft(at.Sub(now)), local)
}

// timeLeft writes a positive duration in its two largest units, rounded up to the minute.
func timeLeft(d time.Duration) string {
	mins := int(math.Ceil(d.Minutes()))
	switch days, hours, minutes := mins/(24*60), mins/60%24, mins%60; {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}
