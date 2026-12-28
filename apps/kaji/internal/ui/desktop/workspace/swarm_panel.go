package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// swarmPanel shows the swarms the session started: what each used of its budget, its tasks with the reason why one waits, and the end of the whole swarm. ending names the swarm its question is about.
func swarmPanel(cx *core.Scope, app *state.AppState, swarms func() []protocol.SwarmInfo, ending *core.Signal[string]) core.Node {
	app.FollowSwarms(cx)
	return core.View{TestID: "track-panel-swarm", Style: core.Style{Gap: 12}, Children: []core.Node{
		core.EachFunc(swarms, func(sw protocol.SwarmInfo) string { return sw.ID }, workspace.EqualSwarm, func(cx *core.Scope, sw func() protocol.SwarmInfo, _ func() int) core.Node {
			return swarmCard(cx, app, sw, ending)
		}),
	}}
}

func swarmCard(cx *core.Scope, app *state.AppState, sw func() protocol.SwarmInfo, ending *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	id := core.Untracked(cx, sw).ID
	stopping := func() bool { return sw().Budget.Stop != nil }
	return core.View{TestID: "swarm-" + id, Style: core.Style{Gap: 8}, Children: []core.Node{
		panelHeader(cx, func() string { return locales.SwarmTitle(cx) + " · " + workspace.SwarmCounts(cx, sw()) }, core.Show{When: app.CanEndSwarms, Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				TestID: "swarm-end",
				TextFunc: func() string {
					if stopping() {
						return locales.SwarmEnding(cx)
					}
					return locales.SwarmEnd(cx)
				},
				Icon:     lucide.Square,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				Disabled: stopping,
				OnPress:  func() { ending.Set(id) },
			}
		}}),
		core.Text{TestID: "swarm-budget", ContentFunc: func() string { return workspace.SwarmBudgetText(cx, sw()) }, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style {
			if stopping() {
				return core.Style{Color: theme.StatusWarning(cx.Dark())}
			}
			return core.Style{Color: colors.Muted()}
		}},
		core.Scroll{Style: core.Style{MaxHeight: core.Pt(240)}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
				core.EachFunc(func() []protocol.SwarmTaskState { return workspace.SwarmTasks(sw()) }, func(t protocol.SwarmTaskState) string { return t.TaskID }, workspace.EqualSwarmTask, func(cx *core.Scope, t func() protocol.SwarmTaskState, _ func() int) core.Node {
					return swarmTaskRow(cx, app, t)
				}),
			}},
		}},
		workspace.SwarmTalk(cx, app, sw),
	}}
}

func swarmTaskRow(cx *core.Scope, app *state.AppState, t func() protocol.SwarmTaskState) core.Node {
	colors := ui.ColorsOf(cx)
	id := core.Untracked(cx, t).TaskID
	detail := func() string { return workspace.SwarmTaskDetail(cx, t()) }
	return core.View{TestID: "swarm-task-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
		theme.Icon(func() *core.SVG { return workspace.SwarmTaskIcon(t()) }, 14, func() core.Color {
			if t().State == protocol.SwarmStateRunning {
				return colors.Accent()
			}
			return colors.Muted()
		}),
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return t().Title }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}, StyleFunc: theme.Colored(colors.Text)},
			core.Show{When: func() bool { return detail() != "" }, Then: func(*core.Scope) core.Node {
				return core.Text{ContentFunc: detail, MaxLines: 3, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted)}
			}},
		}},
		motion.Badge{TextFunc: func() string { return workspace.SwarmTaskLabel(cx, t()) }, VariantFunc: func() ui.BadgeVariant {
			if t().State == protocol.SwarmStateRunning {
				return ui.BadgeAccent
			}
			return ui.BadgeNeutral
		}},
		core.Show{When: func() bool { return workspace.SwarmTaskSession(app, t()) != "" }, Then: func(cx *core.Scope) core.Node {
			return motion.IconButton{TestID: "swarm-task-open-" + id, Icon: lucide.ExternalLink, Size: 22, LabelFunc: func() string { return locales.SubagentOpen(cx) }, OnPress: func() { app.SelectSession(core.Untracked(cx, t).SessionID) }}
		}},
	}}
}

// swarmEndDialog asks before the swarm that ending names is ended.
func swarmEndDialog(cx *core.Scope, app *state.AppState, ending *core.Signal[string]) core.Node {
	return motion.AlertDialog{
		TestID:          "swarm-end-dialog",
		Open:            func() bool { return ending.Get() != "" },
		TitleFunc:       func() string { return locales.SwarmEndTitle(cx) },
		DescriptionFunc: func() string { return locales.SwarmEndMessage(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				ending.Set("")
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { ending.Set("") }},
			{TestID: "swarm-end-confirm", TextFunc: func() string { return locales.SwarmEnd(cx) }, Role: core.AlertDestructive, OnPress: func() {
				id := ending.GetUntracked()
				ending.Set("")
				if id != "" {
					app.EndSwarm(id)
				}
			}},
		},
	}
}
