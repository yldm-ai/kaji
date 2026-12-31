package usageview

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MetricLabel names a window, balance or spend by its ID and length in the user's language. An ID that this app does not know, such as one of a plugin, keeps the daemon's label.
func MetricLabel(cx *core.Scope, m protocol.UsageMetric) string {
	switch m.ID {
	case "credits":
		return locales.UsageCreditsBalance(cx)
	case "monthly_credits":
		return locales.UsageMonthlyCredits(cx)
	case "billing_period":
		return locales.UsageBillingPeriod(cx)
	case "daily_spend":
		return locales.UsageDailySpend(cx)
	case "weekly_spend":
		return locales.UsageWeeklySpend(cx)
	case "monthly_spend":
		return locales.UsageMonthlySpend(cx)
	case "individual_limit":
		return locales.UsageIndividualLimit(cx)
	}
	window := ""
	if namedByLength(m) {
		window = lengthName(cx, m.DurationSeconds, windowNames)
	} else {
		id := strings.TrimPrefix(m.ID, m.ID[:strings.LastIndexByte(m.ID, ':')+1])
		if id == m.ID || m.Scope != "" {
			switch id {
			case "unknown_primary":
				window = locales.UsagePrimaryLimit(cx)
			case "unknown_secondary":
				window = locales.UsageSecondaryLimit(cx)
			case "window":
				window = locales.UsageCurrentWindow(cx)
			}
		}
	}
	switch {
	case window == "":
		return m.Label
	case m.Scope != "":
		return m.Scope + " · " + window
	}
	return window
}

// shortMetricLabel is MetricLabel where space is tight ("5h").
func shortMetricLabel(cx *core.Scope, m protocol.UsageMetric) string {
	short := ""
	if namedByLength(m) {
		short = lengthName(cx, m.DurationSeconds, shortNames)
	}
	switch {
	case short == "":
		return cmp.Or(m.ShortLabel, MetricLabel(cx, m))
	case m.Scope != "":
		return m.Scope + " " + short
	}
	return short
}

// namedByLength reports whether the length of a window says all there is to it beside Scope. An older daemon sends no Scope for a window of one model or feature, whose ID then is none of those that stand for a length.
func namedByLength(m protocol.UsageMetric) bool {
	return m.DurationSeconds > 0 && (m.Scope != "" || m.ID == "five_hour" || m.ID == "weekly" || m.ID == strconv.FormatInt(m.DurationSeconds, 10)+"s")
}

type lengthNames struct {
	week                 func(*core.Scope) string
	days, hours, minutes func(cx *core.Scope, count string) string
}

var (
	windowNames = lengthNames{locales.UsageWindowWeek, locales.UsageWindowDays, locales.UsageWindowHours, locales.UsageWindowMinutes}
	shortNames  = lengthNames{locales.UsageShortWeek, locales.UsageShortDays, locales.UsageShortHours, locales.UsageShortMinutes}
)

// lengthName names a length in its largest whole unit, "" when it is not a whole number of minutes.
func lengthName(cx *core.Scope, seconds int64, names lengthNames) string {
	const minute, hour, day = 60, 3600, 86400
	switch {
	case seconds == 7*day:
		return names.week(cx)
	case seconds%day == 0:
		return names.days(cx, strconv.FormatInt(seconds/day, 10))
	case seconds%hour == 0:
		return names.hours(cx, strconv.FormatInt(seconds/hour, 10))
	case seconds%minute == 0:
		return names.minutes(cx, strconv.FormatInt(seconds/minute, 10))
	}
	return ""
}
