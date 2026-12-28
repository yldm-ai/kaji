package pages

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsHistory is what the turns of the chosen days used: the totals, the days, then each model or project with its tokens and what it cost.
func settingsHistory(cx *core.Scope, app *state.AppState) core.Node {
	h, colors := app.Resources.History, phone.ColorsOf(cx)
	total := usageview.HistoryTotal(cx, app)
	number := func(n int) string { return i18n.FormatInteger(i18n.Language(cx), float64(n)) }
	inset := func(id string, child core.Node) core.Node {
		return core.View{TestID: id, Style: core.Style{Margin: core.Symmetric(0, phone.Inset)}, Children: []core.Node{child}}
	}
	return core.View{TestID: "usage-history", Style: core.Style{Gap: 12}, Children: []core.Node{
		inset("", phone.Segments(cx, "usage-history-days-", usageview.HistoryPeriods, func(n int) string { return usageview.HistoryPeriodLabel(cx, n) }, strconv.Itoa, h.Days.Get, h.SetDays)),
		core.Show{When: func() bool { return usageview.HistoryNote(cx, h) != "" }, Then: func(cx *core.Scope) core.Node {
			return inset("usage-history-note", phone.Label(func() string { return usageview.HistoryNote(cx, h) }, phone.TypeMeta, colors.Muted, 0))
		}},
		usageUnread(cx, h.Unread.Get),
		core.Show{When: func() bool { return total.Get().Turns > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				usageTotals(cx, "usage-history-totals",
					usageTotal(cx, func() string { return locales.UsageHistoryTokens(cx) }, func() string { return usageview.CompactTokens(total.Get().Tokens()) }),
					usageTotal(cx, func() string { return locales.UsageHistorySpend(cx) }, func() string { return usageview.ShortCost(cx, total.Get()) }),
					usageTotal(cx, func() string { return locales.UsageHistoryTurns(cx) }, func() string { return number(total.Get().Turns) }),
				),
				phone.Panel(cx, "", usageview.HistoryDays(cx, h)),
				inset("", phone.Segments(cx, "usage-history-by-", []string{state.UsageByModel, state.UsageByProject}, func(by string) string {
					if by == state.UsageByProject {
						return locales.UsageHistoryProjects(cx)
					}
					return locales.UsageHistoryModels(cx)
				}, func(by string) string { return by }, h.By.Get, h.By.Set)),
				phone.Card(cx, "usage-history-table", core.Each(usageview.HistoryRows(cx, h).Get, func(t protocol.UsageTotal) string { return t.Key }, func(cx *core.Scope, row func() protocol.UsageTotal, _ func() int) core.Node {
					provider, name := usageview.HistoryRowName(cx, row().Key)
					line := prefsui.SettingsLine{TestID: "usage-history-row", Title: name, Lines: 1, Value: func() string { return usageview.HistoryCost(cx, row()) }, Detail: func() string {
						return usageview.CompactTokens(row().Tokens()) + " " + locales.UsageHistoryTokens(cx) + " · " + number(row().Turns) + " " + locales.UsageHistoryTurns(cx)
					}}
					if provider != "" {
						line.Leading = theme.ProviderMark{Provider: provider, Extends: app.ProviderExtends(provider), Size: 21}
					}
					return line
				})),
			}}
		}},
	}}
}
