package ops

import (
	"cmp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/packages/protocol"

	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"strconv"
)

func Page(cx *core.Scope, a *state.AppState) core.Node {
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
		focus.Bar(theme.Textf(func() string { return locales.FocusComputers(cx) }, 18, ui.Semibold, colors.Text), core.View{Style: ui.FillRest}, motion.Badge{TextFunc: func() string { return locales.FocusRunning(cx) + "   " + running() }}, motion.IconButton{TestID: "ops-refresh", Icon: lucide.RefreshCw, Size: 26, LabelFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: a.Nodes.Refresh}),
		core.View{Style: core.Style{Padding: core.Symmetric(0, 16), Gap: 14}, Children: []core.Node{
			activity(cx, a), screens.NodesDashboard(cx, a),
		}},
	}})
}

func activity(cx *core.Scope, a *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	tasks := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		var waiting, running []protocol.SessionSnapshot
		for _, s := range a.Sessions.Get() {
			if s.Archived {
				continue
			}
			if protocol.SessionNeedsInput(s) {
				waiting = append(waiting, s)
			} else if s.ActiveTurnID != "" {
				running = append(running, s)
			}
		}
		return append(waiting, running...)
	}, nil)
	return core.Show{When: func() bool { return len(tasks.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			theme.Textf(func() string { return locales.OpsActivity(cx) }, 13, ui.Medium, colors.Muted),
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(180)}, Children: []core.Node{
				core.EachFunc(tasks.Get, func(s protocol.SessionSnapshot) string { return s.ID }, state.EqualSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
					return focus.Entry(cx, "ops-task-"+item().ID, lucide.Activity, func() string { return cmp.Or(item().Title, item().Provider, item().ID) }, func() string {
						s := item()
						label := locales.FocusRunning(cx)
						if protocol.SessionNeedsInput(s) {
							label = locales.FlowAttention(cx)
						}
						for _, w := range a.Workspaces.Get() {
							if w.ID == s.WorkspaceID {
								return label + " · " + a.WorkspaceChoice(w)
							}
						}
						return label
					}, nil, func() { a.OpenSession(item().ID) })
				}),
			}},
		}}
	}}
}
