package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nodeDaemons shows the last change of the version of a node's daemon, with the actions to update and roll back.
func nodeDaemons(cx *core.Scope, app *state.AppState, id string, item func() state.Node, compact bool) core.Node {
	colors := ui.ColorsOf(cx)
	status := func() protocol.DaemonVersions {
		if v := item().Versions; v != nil {
			return *v
		}
		return protocol.DaemonVersions{}
	}
	blocked := func() bool {
		r := status().Rollout
		return app.Nodes.Sending(item().ID) || r != nil && r.State == protocol.RolloutRunning
	}
	action := func(id string, text func(*core.Scope) string, icon func() *core.SVG, disabled func() bool, req func() protocol.DaemonVersionAction) core.Node {
		return motion.Action{
			TestID:   id,
			TextFunc: func() string { return text(cx) },
			Icon:     icon,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: disabled,
			OnPress:  func() { app.Nodes.Ask(item(), req()) },
		}
	}
	// A phone puts the buttons under the words.
	row := func(testID string, words, control core.Node) core.Node {
		style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}
		if compact {
			style = core.Style{AlignItems: core.AlignStart, Gap: 8}
			return core.View{TestID: testID, Style: style, Children: []core.Node{words, control}}
		}
		return core.View{TestID: testID, Style: style, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{words}}, control,
		}}
	}
	head := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}
	title := core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Medium, FontVariant: core.FontTabularNums}
	return core.View{TestID: id, Style: core.Style{Gap: 12}, Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: theme.Filled(colors.Line)},
		row(id+"-updates", core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
			core.View{Style: head, Children: []core.Node{
				core.Text{ContentFunc: func() string { return locales.ClusterUpdates(cx) }, MaxLines: 1, Style: title, StyleFunc: theme.Colored(colors.Text)},
				clusterRolloutBadge(cx, id+"-rollout-state", func() *protocol.DaemonRollout { return status().Rollout }),
			}},
			core.Show{When: func() bool { return status().Rollout != nil }, Then: func(cx *core.Scope) core.Node {
				return nodeText(func() string { return clusterRolloutText(cx, status().Rollout) }, colors.Muted, 4, 16)
			}},
			nodeText(func() string { return clusterUpdateText(cx, status().Update) }, colors.Muted, 3, 16),
		}}, core.Show{When: func() bool { return item().CanManage }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: []core.Node{
				core.Show{When: func() bool { return status().Previous != "" }, Then: func(cx *core.Scope) core.Node {
					return action(id+"-rollback", locales.ClusterRollBack, nil, blocked, func() protocol.DaemonVersionAction {
						return protocol.DaemonVersionAction{Action: protocol.DaemonRollBack}
					})
				}},
				core.Show{When: func() bool { return status().Update != nil }, Then: func(cx *core.Scope) core.Node {
					return action(id+"-update", locales.ClusterUpdateNow, lucide.RefreshCw, func() bool { return blocked() || clusterChecking(status().Update) }, func() protocol.DaemonVersionAction {
						return protocol.DaemonVersionAction{Action: protocol.DaemonUpdate}
					})
				}},
			}}
		}}),
	}}
}

// nodeConfirmDialog asks before an action on the daemon of any of the nodes: an update when harmless, else a rollback.
func nodeConfirmDialog(cx *core.Scope, app *state.AppState, harmless bool) core.Node {
	asked := func() *state.NodeAction {
		if a := app.Nodes.Confirming(); a != nil && (a.Req.Action == protocol.DaemonUpdate) == harmless {
			return a
		}
		return nil
	}
	// The host stays named while the dialog closes.
	var last state.NodeAction
	current := func() state.NodeAction {
		if a := asked(); a != nil {
			last = *a
		}
		return last
	}
	return clusterConfirmDialog(cx, clusterConfirm{
		TestID: "settings-nodes-confirm",
		Request: func() *protocol.DaemonVersionAction {
			if a := asked(); a != nil {
				return &a.Req
			}
			return nil
		},
		Status:   func(protocol.DaemonVersionAction) protocol.DaemonVersions { return app.Nodes.Cluster(current().NodeID) },
		Host:     func() string { return current().Name },
		Harmless: harmless,
		Close:    app.Nodes.Dismiss,
		Run:      app.Nodes.RunConfirmed,
	})
}
