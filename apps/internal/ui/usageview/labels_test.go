package usageview

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A window is named by its length and what it counts alone. The label of the daemon stays for an ID that the app does not know, and for a window of one model from a daemon that does not say which.
func TestWindowsAreNamedInTheUsersLanguage(t *testing.T) {
	const hour, week = 3600, 7 * 86400
	metrics := []protocol.UsageMetric{
		{ID: "five_hour", Label: "5-hour window", ShortLabel: "5h", DurationSeconds: 5 * hour},
		{ID: "weekly", Label: "7-day window", ShortLabel: "wk", DurationSeconds: week},
		{ID: "weekly_opus", Label: "7-day window · Opus", ShortLabel: "Opus wk", DurationSeconds: week, Model: "opus", Scope: "Opus"},
		{ID: "limit:spark:86400s", Label: "Spark · 1-day", ShortLabel: "Spark 1d", DurationSeconds: 86400, Scope: "Spark"},
		{ID: "900s", Label: "15-minute", ShortLabel: "15m", DurationSeconds: 900},
		{ID: "unknown_primary", Label: "Primary limit"},
		{ID: "weekly_opus", Label: "7-day window · Opus", ShortLabel: "Opus wk", DurationSeconds: week, Model: "opus"},
		{ID: "90s", Label: "90-second", ShortLabel: "90s", DurationSeconds: 90},
		{ID: "acme", Label: "Acme seats", DurationSeconds: week},
	}
	for locale, want := range map[string][2]string{
		"en": {
			"5-hour window|Weekly window|Opus · Weekly window|Spark · 1-day window|15-minute window|Primary limit|7-day window · Opus|90-second|Acme seats",
			"5h|wk|Opus wk|Spark 1d|15m|Primary limit|Opus wk|90s|Acme seats",
		},
		"ja": {
			"5時間の上限|週間の上限|Opus · 週間の上限|Spark · 1日間の上限|15分間の上限|主要な上限|7-day window · Opus|90-second|Acme seats",
			"5時間|週|Opus 週|Spark 1日|15分|主要な上限|Opus wk|90s|Acme seats",
		},
		"zh-Hans": {
			"5 小时限额|每周限额|Opus · 每周限额|Spark · 1 天限额|15 分钟限额|主要限额|7-day window · Opus|90-second|Acme seats",
			"5 小时|周|Opus 周|Spark 1 天|15 分|主要限额|Opus wk|90s|Acme seats",
		},
	} {
		var long, short []string
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			for _, m := range metrics {
				long, short = append(long, MetricLabel(cx, m)), append(short, shortMetricLabel(cx, m))
			}
			return core.View{}
		}, nsgotest.Environment(core.Environment{Locale: locale}))
		if got := [2]string{strings.Join(long, "|"), strings.Join(short, "|")}; got != want {
			t.Errorf("%s: %q, want %q", locale, got, want)
		}
	}
}
