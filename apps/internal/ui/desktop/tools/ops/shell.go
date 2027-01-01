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
	tasks           []protocol.SessionSnapshot
	waiting, failed int
}

func (q queue) rows(filter state.SessionCategory) []protocol.SessionSnapshot {
	end := len(q.tasks) - q.failed
	switch filter {
	case state.SessionsNeedsInput:
		return q.tasks[:q.waiting]
	case state.SessionsRunning:
		return q.tasks[q.waiting:end]
	case state.SessionsFailed:
		return q.tasks[end:]
	default:
		return q.tasks
	}
}

// activityState is the state of a session as the daemon tells it. An app can have the mark of a request before the request, which the daemon takes for a mark that was left over.
func activityState(s protocol.SessionSnapshot) string {
	if protocol.SessionNeedsInput(s) {
		return protocol.HookStateNeedsInput
	}
	return protocol.SessionHookState(s)
}

func activityQueue(sessions []protocol.SessionSnapshot) queue {
	var waiting, running, failed []protocol.SessionSnapshot
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		switch activityState(s) {
		case protocol.HookStateNeedsInput, protocol.HookStateBlocked:
			waiting = append(waiting, s)
		case protocol.HookStateFailed:
			failed = append(failed, s)
		case protocol.HookStateRunning:
			running = append(running, s)
		default:
			if s.ActiveTurnID != "" {
				running = append(running, s)
			}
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
	slices.SortStableFunc(failed, func(a, b protocol.SessionSnapshot) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return queue{tasks: slices.Concat(waiting, running, failed), waiting: len(waiting), failed: len(failed)}
}

func Page(cx *core.Scope, a *state.AppState, query *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	work := core.NewMemoFunc(cx, func() queue { return activityQueue(a.Sessions.Get()) }, nil)
	filter := core.NewSignal(cx, state.SessionsAll)
	cx.Effect(func() {
		_ = a.ActiveHostID.Get()
		filter.Set(state.SessionsAll)
	})
	tabs := motion.Tabs[state.SessionCategory]{TestID: "ops-filters", Value: filter.Get, OnChange: filter.Set, OptionsFunc: func() []ui.Option[state.SessionCategory] {
		q := work.Get()
		tab := func(category state.SessionCategory, label string) ui.Option[state.SessionCategory] {
			return ui.Option[state.SessionCategory]{TestID: "ops-filter-" + string(category), Value: category, Label: label + "   " + strconv.Itoa(len(q.rows(category)))}
		}
		return []ui.Option[state.SessionCategory]{
			tab(state.SessionsAll, locales.FocusAll(cx)),
			tab(state.SessionsNeedsInput, locales.FlowAttention(cx)),
			tab(state.SessionsRunning, locales.FocusRunning(cx)),
			tab(state.SessionsFailed, locales.FlowFailed(cx)),
		}
	}}
	return focus.Split(cx, core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(theme.Icon(lucide.Rocket, 16, colors.Accent), theme.Textf(func() string { return locales.PaneDeploy(cx) }, 15, ui.Semibold, colors.Text)),
		focus.Workspaces(cx, a, query, func(id string) { a.SelectWorkspace(id); a.ShowPane(state.PaneDeploy) }),
	}}, core.Scroll{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(theme.Textf(func() string { return locales.FocusComputers(cx) }, 18, ui.Semibold, colors.Text), core.View{Style: ui.FillRest}, motion.IconButton{TestID: "ops-refresh", Icon: lucide.RefreshCw, Size: 26, LabelFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: a.Nodes.Refresh}),
		core.View{Style: core.Style{Padding: core.Symmetric(0, 16), Gap: 14}, Children: []core.Node{
			tabs,
			activity(cx, a, func() []protocol.SessionSnapshot { return work.Get().rows(filter.Get()) }),
			core.Show{When: func() bool { return filter.Get() != state.SessionsAll && len(work.Get().rows(filter.Get())) == 0 }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "ops-no-matches", ContentFunc: func() string { return locales.FlowNoMatch(cx) }, Style: core.Style{FontSize: 13, Padding: core.Symmetric(6, 12)}, StyleFunc: theme.Colored(colors.Muted)}
			}},
			screens.NodesDashboard(cx, a, true),
		}},
	}})
}

func activity(cx *core.Scope, a *state.AppState, tasks func() []protocol.SessionSnapshot) core.Node {
	return core.Show{When: func() bool { return len(tasks()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(180)}, Children: []core.Node{
				core.EachFunc(tasks, func(s protocol.SessionSnapshot) string { return s.ID }, state.EqualSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
					return focus.Entry(cx, "ops-task-"+item().ID, lucide.Activity, func() string { return cmp.Or(item().Title, item().Provider, item().ID) }, func() string {
						s := item()
						label := locales.FocusRunning(cx)
						switch activityState(s) {
						case protocol.HookStateNeedsInput, protocol.HookStateBlocked:
							label = locales.FlowAttention(cx)
						case protocol.HookStateFailed:
							label = locales.FlowFailed(cx)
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
