package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"

	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"strconv"
)

var Client = focus.Client("Ops", lucide.Activity, state.NavFleet, page)

func page(cx *core.Scope, a *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	running := func() string {
		n := 0
		for _, s := range a.Sessions.Get() {
			if !s.Archived && s.ActiveTurnID != "" {
				n++
			}
		}
		return strconv.Itoa(n)
	}
	return focus.Split(cx, core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(theme.Icon(lucide.Rocket, 16, colors.Accent), theme.Textf(func() string { return locales.PaneDeploy(cx) }, 15, ui.Semibold, colors.Text)),
		focus.Workspaces(cx, a, func(id string) { a.SelectWorkspace(id); a.ShowPane(state.PaneDeploy) }),
	}}, core.Scroll{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(theme.Textf(func() string { return locales.FocusComputers(cx) }, 18, ui.Semibold, colors.Text), core.View{Style: ui.FillRest}, motion.Badge{TextFunc: func() string { return locales.FocusRunning(cx) + "   " + running() }}, motion.IconButton{TestID: "ops-refresh", Icon: lucide.RefreshCw, Size: 26, LabelFunc: func() string { return locales.PullsRefresh(cx) }, OnPress: a.Nodes.Refresh}),
		core.View{Style: core.Style{Padding: core.Symmetric(0, 16), Gap: 14}, Children: []core.Node{
			screens.NodesDashboard(cx, a),
		}},
	}})
}
