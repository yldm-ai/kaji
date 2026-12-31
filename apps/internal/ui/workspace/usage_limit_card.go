package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// usageLimitResumedRow is the activity row for the continuation of a turn that a usage limit stopped; its prompt is the daemon's, not a user message.
func usageLimitResumedRow(cx *core.Scope, item func() protocol.TimelineItem) core.Node {
	return goOnRow(cx, "usage-limit-resumed-row", lucide.TimerReset, func() string { return UsageLimitResumedText(cx, item()) })
}

// UsageLimitResumedText says who continued the turn of item, a TimelineUsageResumed row: Kaji once the limit was reset, or the user. Phones say the same.
func UsageLimitResumedText(cx *core.Scope, item protocol.TimelineItem) string {
	if item.ByUser {
		return locales.UsageLimitResumedByUser(cx)
	}
	return locales.UsageLimitResumed(cx)
}

// wentOnRow stands for a prompt with which the daemon told the session to go on with work that was cut short (TimelineItem.GoOn).
func wentOnRow(cx *core.Scope) core.Node {
	return goOnRow(cx, "went-on-row", lucide.RotateCw, func() string { return locales.WentOn(cx) })
}

func goOnRow(cx *core.Scope, id string, icon func() *core.SVG, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: id,
		Style:  core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(icon, 13, colors.Muted),
			noticeText(text, colors.Muted),
		},
	}
}

// UsageResetClock formats a reset time as a clock time, adding the weekday when it is not today.
func UsageResetClock(cx *core.Scope, reset, now time.Time) string {
	lang := i18n.WithHourCycle(cx, i18n.Language(cx))
	at := reset.In(now.Location())
	skeleton := "jm"
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		skeleton = "Ejm"
	}
	return i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: skeleton})
}
