package workspace

import (
	"cmp"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CostUnknown reports whether item says that the cost limits of the session do not hold.
func CostUnknown(item protocol.TimelineItem) bool {
	return item.ErrorCode == protocol.ErrorCodeCostUnpriced || item.ErrorCode == protocol.ErrorCodeCostUnreported
}

// CostUnknownText says why the cost limits of a session do not hold.
func CostUnknownText(cx *core.Scope, app *state.AppState, item protocol.TimelineItem) string {
	if item.ErrorCode == protocol.ErrorCodeCostUnpriced && item.TurnModel != "" {
		return locales.CostUnpriced(cx, item.TurnModel)
	}
	agent := item.FromProvider
	if p := app.ProviderByID(agent); p != nil {
		agent = cmp.Or(p.Label, agent)
	}
	return locales.CostUnreported(cx, agent)
}

// costUnknownNotice is the timeline warning of a session whose cost limits do not hold, with the way to the prices of its agent's models.
func costUnknownNotice(cx *core.Scope, app *state.AppState, item protocol.TimelineItem) core.Node {
	warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
	children := []core.Node{
		theme.Icon(lucide.CircleDollarSign, 13, warning),
		noticeText(func() string { return CostUnknownText(cx, app, item) }, warning),
	}
	if item.ErrorCode == protocol.ErrorCodeCostUnpriced {
		children = append(children, motion.Action{
			TestID:   "cost-enter-price",
			TextFunc: func() string { return locales.CostEnterPrice(cx) },
			Size:     ui.SizeSmall,
			Variant:  ui.ButtonOutline,
			OnPress:  func() { app.OpenProviderDetails(item.FromProvider) },
		})
	}
	return core.View{
		TestID:   "cost-unknown-notice",
		Style:    core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: children,
	}
}

// TurnCost is what a turn cost, "" when its agent tells nothing about it.
func TurnCost(cx *core.Scope, u protocol.SessionUsage) string {
	cost := ""
	if u.TotalCostUSD > 0 {
		cost = fmt.Sprintf("$%.4f", u.TotalCostUSD)
	}
	switch {
	case !u.CostUnknown:
		return cost
	case cost == "":
		return locales.CostNotKnown(cx)
	}
	return locales.CostAtLeast(cx, cost)
}
