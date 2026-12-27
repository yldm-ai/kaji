package workspace

import (
	"math"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnRetryText says in the app's language when the turn of row, which failed for a passing reason, is tried again. It counts the wait down and says after it only what happened, as the turn may have been stopped meanwhile.
func TurnRetryText(cx *core.Scope, app *state.AppState, row protocol.TimelineRow) func() string {
	r := *row.Item.Retry
	attempt, limit := strconv.Itoa(r.Attempt), strconv.Itoa(r.Max)
	until := row.Timestamp.Add(time.Duration(r.WaitSeconds) * time.Second)
	now := cx.WallTime
	if core.Untracked(cx, func() bool { return app.HostTime(cx.WallTime()).Before(until) }) {
		now = EverySecond(cx)
	}
	return func() string {
		left := int(math.Ceil(until.Sub(app.HostTime(now())).Seconds()))
		switch {
		case left <= 0:
			return locales.TurnRetryOver(cx, attempt, limit)
		case left < 60:
			return locales.TurnRetrySeconds(cx, strconv.Itoa(left), attempt, limit)
		}
		return locales.TurnRetryMinutes(cx, strconv.Itoa((left+59)/60), attempt, limit)
	}
}

// turnRetryNotice is the timeline warning of a turn that is tried again, with what the agent reported below it. Such a row never changes once appended.
func turnRetryNotice(cx *core.Scope, app *state.AppState, row protocol.TimelineRow) core.Node {
	r, text := *row.Item.Retry, TurnRetryText(cx, app, row)
	warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
	children := []core.Node{core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MaxWidth: core.Pct(100)},
		Children: []core.Node{
			theme.Icon(lucide.RefreshCw, 13, warning),
			noticeText(text, warning),
		},
	}}
	if r.Error != "" {
		children = append(children, core.Text{
			ContentFunc: func() string { return r.Error },
			Style:       core.Style{FontSize: 11.5, TextAlign: core.TextAlignCenter},
			StyleFunc:   func() core.Style { return core.Style{Color: ui.ColorsOf(cx).Muted()} },
		})
	}
	return core.View{
		TestID:   "turn-retry-notice",
		Style:    core.Style{AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(4, 8)},
		Children: children,
	}
}
