package pages

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsHistory is what the turns of the chosen period used: the totals, the chart, provider/metric controls, and grouped breakdown.
func settingsHistory(cx *core.Scope, app *state.AppState) core.Node {
	h, colors := app.Resources.History, phone.ColorsOf(cx)
	total := usageview.HistoryTotal(cx, app)
	number := func(n int) string { return i18n.FormatInteger(i18n.Language(cx), float64(n)) }
	inset := func(id string, child core.Node) core.Node {
		return core.View{TestID: id, Style: core.Style{Margin: core.Symmetric(0, phone.Inset)}, Children: []core.Node{child}}
	}
	providerChips := core.NewMemoFunc(cx, func() []phone.Chip {
		ps := h.Providers()
		if len(ps) <= 1 {
			return nil
		}
		out := make([]phone.Chip, 0, len(ps)+1)
		out = append(out, phone.Chip{ID: "", Text: locales.PullsFilterAll(cx)})
		for _, p := range ps {
			out = append(out, phone.Chip{ID: p, Text: p})
		}
		return out
	}, slices.Equal[[]phone.Chip])
	return core.View{TestID: "usage-history", Style: core.Style{Gap: 12}, Children: []core.Node{
		inset("", phone.Segments(cx, "usage-history-days-", usageview.HistoryPeriods, func(n int) string { return usageview.HistoryPeriodLabel(cx, n) }, strconv.Itoa, h.Days.Get, h.SetDays)),
		inset("", phone.Segments(cx, "usage-history-metric-", []string{state.UsageMetricTokens, state.UsageMetricCost}, func(m string) string {
			if m == state.UsageMetricCost {
				return locales.PhThreadCost(cx)
			}
			return locales.UsageHistoryTokens(cx)
		}, func(m string) string { return m }, h.Metric.Get, h.Metric.Set)),
		core.Show{When: func() bool { return len(providerChips.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Chips(cx, "usage-history-provider", providerChips.Get, h.Provider.Get, h.SetProvider)
		}},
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
				inset("", phone.Segments(cx, "usage-history-by-", []string{state.UsageByModel, state.UsageByProvider, state.UsageByProject, state.UsageByWorkdir}, func(by string) string {
					switch by {
					case state.UsageByProvider:
						return locales.SettingsProviders(cx)
					case state.UsageByProject:
						return locales.UsageHistoryProjects(cx)
					case state.UsageByWorkdir:
						return locales.ShellTabFolder(cx)
					}
					return locales.UsageHistoryModels(cx)
				}, func(by string) string { return by }, h.By.Get, h.By.Set)),
				phone.Card(cx, "usage-history-table", core.Each(usageview.HistoryRows(cx, h).Get, func(t protocol.UsageTotal) string { return h.By.Get() + "\x1f" + t.Key }, func(cx *core.Scope, row func() protocol.UsageTotal, _ func() int) core.Node {
					by := core.Untracked(cx, h.By.Get)
					provider, name := usageview.HistoryRowNameFor(cx, by, row().Key)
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
