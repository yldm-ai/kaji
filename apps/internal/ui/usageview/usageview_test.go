package usageview

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The daemon names what it counts in its own session history in English. The app says it in the user's language, and leaves the names of a provider as they are.
func TestMetricValueInTheUsersLanguage(t *testing.T) {
	metrics := []protocol.UsageMetric{
		{Label: "Sessions", Used: 35, Unit: "sessions"},
		{Label: "Input tokens", Used: 5460, Unit: "tokens"},
		{Label: "Recorded cost", Used: 1.5, Unit: "usd"},
		{Label: "Credits", Used: 12, Unit: "credits"},
	}
	for locale, want := range map[string]string{
		"en":      "Sessions: 35|Input tokens: 5,460|Recorded Spend: $1.5000|Credits: 12 credits",
		"ja":      "セッション: 35|入力トークン: 5,460|記録済み費用: $1.5000|Credits: 12 credits",
		"zh-Hans": "会话: 35|输入 Token: 5,460|已记录费用: $1.5000|Credits: 12 credits",
	} {
		var got []string
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			for _, m := range metrics {
				got = append(got, MetricValue(cx, m))
			}
			return core.View{}
		}, nsgotest.Environment(core.Environment{Locale: locale}))
		if s := strings.Join(got, "|"); s != want {
			t.Errorf("%s: %s, want %s", locale, s, want)
		}
	}
}
