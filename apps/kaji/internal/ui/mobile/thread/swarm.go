package thread

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// swarmRows are the swarms the session started, on the sheet of what goes on beside the turn: what each used of its budget, the tasks that have no session to open yet with the reason why, and the end of the whole swarm. The tasks at work and done are sessions, which the sheet lists anyway.
func (t *phoneThread) swarmRows(cx *core.Scope) core.Node {
	app, colors := t.App, t.colors
	follow := core.Show{When: t.asides.Get, Then: func(cx *core.Scope) core.Node {
		app.FollowSwarms(cx)
		return core.Group{}
	}}
	return core.Group{follow, core.EachFunc(workspace.SwarmsMemo(cx, app, t.SessionID), func(sw protocol.SwarmInfo) string { return sw.ID }, workspace.EqualSwarm, func(cx *core.Scope, sw func() protocol.SwarmInfo, _ func() int) core.Node {
		id := core.Untracked(cx, sw).ID
		stopping := func() bool { return sw().Budget.Stop != nil }
		return core.Group{
			asideRow{TestID: "swarm-row-" + id, Icon: theme.Icon(lucide.Network, 20, colors.Text), Text: func() string { return workspace.SwarmProgress(cx, []protocol.SwarmInfo{sw()}) }, Detail: func() string {
				return workspace.SwarmCounts(cx, sw()) + "\n" + workspace.SwarmBudgetText(cx, sw())
			}},
			core.EachFunc(func() []protocol.SwarmTaskState {
				var out []protocol.SwarmTaskState
				for _, task := range workspace.SwarmTasks(sw()) {
					if workspace.SwarmTaskSession(app, task) == "" {
						out = append(out, task)
					}
				}
				return out
			}, func(task protocol.SwarmTaskState) string { return task.TaskID }, workspace.EqualSwarmTask, func(cx *core.Scope, task func() protocol.SwarmTaskState, _ func() int) core.Node {
				return asideRow{TestID: "swarm-task-" + core.Untracked(cx, task).TaskID, Icon: theme.Icon(func() *core.SVG { return workspace.SwarmTaskIcon(task()) }, 20, colors.Muted), Text: func() string { return task().Title }, Detail: func() string {
					if detail := workspace.SwarmTaskDetail(cx, task()); detail != "" {
						return workspace.SwarmTaskLabel(cx, task()) + " · " + detail
					}
					return workspace.SwarmTaskLabel(cx, task())
				}}
			}),
			core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Left: 16, Right: 16, Top: 6, Bottom: 6}}, Children: []core.Node{workspace.SwarmTalk(cx, app, sw)}},
			core.Show{When: app.CanEndSwarms, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "swarm-end", Icon: lucide.Square, Danger: true, Disabled: stopping, Text: func() string {
					if stopping() {
						return locales.SwarmEnding(cx)
					}
					return locales.SwarmEnd(cx)
				}, OnPress: func() {
					t.asides.Set(false)
					t.endingSwarm.Set(id)
				}}
			}},
			phone.Hairline(cx, reviewui.StepEdge),
		}
	})}
}

// swarmEndDialog asks before a swarm is ended.
func swarmEndDialog(cx *core.Scope, app *state.AppState, ending *core.Signal[string]) core.Node {
	return motion.AlertDialog{TestID: "swarm-end-dialog", Open: func() bool { return ending.Get() != "" }, OnOpenChange: func(open bool, _ base.Reason) {
		if !open {
			ending.Set("")
		}
	}, TitleFunc: func() string { return locales.SwarmEndTitle(cx) }, DescriptionFunc: func() string { return locales.SwarmEndMessage(cx) }, Actions: []ui.AlertAction{
		{TestID: "swarm-end-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
		{TestID: "swarm-end-confirm", Role: core.AlertDestructive, TextFunc: func() string { return locales.SwarmEnd(cx) }, OnPress: func() {
			if id := ending.GetUntracked(); id != "" {
				app.EndSwarm(id)
			}
			ending.Set("")
		}},
	}}
}
