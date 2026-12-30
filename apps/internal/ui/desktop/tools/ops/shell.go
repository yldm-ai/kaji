package ops

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type queue struct {
	tasks   []protocol.SessionSnapshot
	waiting int
}

func activityQueue(sessions []protocol.SessionSnapshot) queue {
	var waiting, running []protocol.SessionSnapshot
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		if protocol.SessionNeedsInput(s) {
			waiting = append(waiting, s)
		} else if s.ActiveTurnID != "" {
			running = append(running, s)
		}
	}
	slices.SortStableFunc(waiting, func(a, b protocol.SessionSnapshot) int {
		x, y := protocol.SessionNeedsInputSince(a), protocol.SessionNeedsInputSince(b)
		switch {
		case x == nil && y == nil:
			return 0
		case x == nil:
			return 1
		case y == nil:
			return -1
		default:
			return x.Compare(*y)
		}
	})
	return queue{tasks: append(waiting, running...), waiting: len(waiting)}
}

func Page(cx *core.Scope, a *state.AppState, query *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	work := core.NewMemoFunc(cx, func() queue { return activityQueue(a.Sessions.Get()) }, nil)
	running := func() string {
		q := work.Get()
		return strconv.Itoa(len(q.tasks) - q.waiting)
	}
	return focus.Split(cx, core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(theme.Icon(lucide.Rocket, 16, colors.Accent), theme.Textf(func() string { return locales.PaneDeploy(cx) }, 15, ui.Semibold, colors.Text)),
		focus.Workspaces(cx, a, query, func(id string) { a.SelectWorkspace(id); a.ShowPane(state.PaneDeploy) }),
	}}, core.Scroll{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(theme.Textf(func() string { return locales.FocusComputers(cx) }, 18, ui.Semibold, colors.Text), core.View{Style: ui.FillRest}, core.Show{When: func() bool { return work.Get().waiting > 0 }, Then: func(cx *core.Scope) core.Node {
			return motion.Badge{TextFunc: func() string { return locales.FlowAttention(cx) + "   " + strconv.Itoa(work.Get().waiting) }}
		}}, motion.Badge{TextFunc: func() string { return locales.FocusRunning(cx) + "   " + running() }}, motion.IconButton{TestID: "ops-refresh", Icon: lucide.RefreshCw, Size: 26, LabelFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: a.Nodes.Refresh}),
		core.View{Style: core.Style{Padding: core.Symmetric(0, 16), Gap: 14}, Children: []core.Node{
			activity(cx, a, func() []protocol.SessionSnapshot { return work.Get().tasks }), screens.NodesDashboard(cx, a, true),
		}},
	}})
}

func activity(cx *core.Scope, a *state.AppState, tasks func() []protocol.SessionSnapshot) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return len(tasks()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			theme.Textf(func() string { return locales.OpsActivity(cx) }, 13, ui.Medium, colors.Muted),
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(180)}, Children: []core.Node{
				core.EachFunc(tasks, func(s protocol.SessionSnapshot) string { return s.ID }, state.EqualSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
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
