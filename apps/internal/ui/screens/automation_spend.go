package screens

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// automationSpend says what the automations of the host spent today, and that they wait for tomorrow once their budget is used up. It shows nothing before the first turn of a day without a budget, or for a host that does not count.
func automationSpend(cx *core.Scope, app *state.AppState) core.Node {
	spend := func() protocol.AutomationSpend {
		if s := app.ScheduleRuntime.Get().Spend; s != nil {
			return *s
		}
		return protocol.AutomationSpend{}
	}
	stopped := func() bool { return spend().StoppedUntil != nil }
	compact := compactMemo(cx)
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { s := spend(); return s.LimitUSD > 0 || s.SpentUSD > 0 || s.Turns > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "automation-spend",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.Symmetric(2, 16), FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					if compact.Get() {
						// Under the action of the page, which stands at the start of a phone's line.
						return core.Style{JustifyContent: core.JustifyStart}
					}
					return core.Style{}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 2, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{TestID: "automation-spend-today", ContentFunc: func() string { return automationSpendText(cx, spend()) }, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style {
								if stopped() {
									return core.Style{Color: theme.StatusWarning(cx.Dark())}
								}
								return core.Style{Color: colors.Muted()}
							}},
							core.Show{When: func() bool { return len(spend().Unpriced) > 0 }, Then: func(cx *core.Scope) core.Node {
								return core.Text{TestID: "automation-spend-unknown", ContentFunc: func() string {
									s := spend()
									return locales.AutomationSpendUnknown(cx, s.UnpricedTurns(), strings.Join(providerNames(app, s.UnpricedProviders()), ", "))
								}, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
							}},
						},
					},
					motion.IconButton{
						TestID:    "automation-spend-settings",
						Icon:      lucide.Settings2,
						Size:      24,
						LabelFunc: func() string { return locales.SettingsLimitsAutomationDay(cx) },
						OnPress:   func() { app.OpenSetting("limits.automation-day") },
					},
				},
			}
		},
	}
}

func automationSpendText(cx *core.Scope, s protocol.AutomationSpend) string {
	usd := func(v float64) string { return fmt.Sprintf("$%.2f", v) }
	switch {
	case s.StoppedUntil != nil:
		return locales.AutomationSpendStopped(cx, usd(s.SpentUSD), usd(s.LimitUSD), s.StoppedUntil.Local().Format("15:04"))
	case s.LimitUSD > 0:
		return locales.AutomationSpendOf(cx, usd(s.SpentUSD), usd(s.LimitUSD))
	}
	return locales.AutomationSpendToday(cx, usd(s.SpentUSD))
}

// providerNames are the names of the providers with these IDs as the host gives them.
func providerNames(app *state.AppState, ids []string) []string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = id
		if p := app.ProviderByID(id); p != nil && p.Label != "" {
			names[i] = p.Label
		}
	}
	return names
}
