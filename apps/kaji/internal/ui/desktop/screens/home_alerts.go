package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	uiworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// homeAlerts are the schedules, workflows and bots that need the user, on the hosts the list takes, above the workspaces.
func homeAlerts(cx *core.Scope, app *state.AppState) core.Node {
	return core.Each(app.ScopedAutomationAlerts, state.AutomationAlert.Key, func(cx *core.Scope, alert func() state.AutomationAlert, _ func() int) core.Node {
		return homeAlert(cx, app, alert)
	})
}

func homeAlert(cx *core.Scope, app *state.AppState, alert func() state.AutomationAlert) core.Node {
	colors := ui.ColorsOf(cx)
	key, kind := alert().Key(), alert().Kind
	tint := func() core.Color { return theme.AttentionColor(kind, cx.Dark(), colors.Faint()) }
	open := func() { app.OpenAutomationAlert(core.Untracked(cx, alert)) }
	offline := func() bool { return alert().Offline }
	actions := []core.Node{}
	if alert().CanDismiss() {
		actions = append(actions, motion.IconButton{
			TestID: "home-alert-done-" + key, Icon: lucide.Check, Size: 26, IconSize: 14,
			LabelFunc: func() string { return locales.InboxMarkDone(cx) },
			Tooltip:   func() string { return locales.InboxMarkDone(cx) },
			Disabled:  offline,
			OnPress:   func() { app.DismissAutomationAlert(core.Untracked(cx, alert)) },
		})
	}
	actions = append(actions, motion.IconButton{
		TestID: "home-alert-open-" + key, Icon: lucide.ArrowRight, Size: 26, IconSize: 14,
		LabelFunc: func() string { return locales.ShellOpen(cx) },
		Tooltip:   func() string { return locales.ShellOpen(cx) },
		Disabled:  offline,
		OnPress:   open,
	})
	return core.View{
		TestID: "home-alert-" + key,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Margin: core.Edges{Top: 8}, Padding: core.Symmetric(6, 8), CornerRadius: 8, MinWidth: core.Pt(0), Borders: core.Edges{Left: 3}},
		StyleFunc: func() core.Style {
			s := core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Left: tint()}, Hover: &core.Style{Background: colors.Now().Selection}}
			if offline() {
				s.Opacity = core.Alpha(0.55)
			}
			return s
		},
		Children: []core.Node{
			motion.Button{
				TestID:    "home-alert-select-" + key,
				LabelFunc: func() string { return alert().Name },
				Disabled:  offline,
				OnPress:   func(core.PressEvent) { open() },
				Style:     core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(180), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Icon{
						SVGFunc:   theme.AttentionGlyph(kind),
						LabelFunc: func() string { return theme.AttentionLabel(cx, kind) },
						Style:     core.Style{Width: core.Pt(15), Height: core.Pt(15), FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style { return core.Style{Color: tint()} },
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.Text{ContentFunc: func() string { return alert().Name }, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
									theme.Textf(func() string { return uiworkspace.MessageWhen(cx, app, alert().At) }, 12, ui.Regular, colors.Faint),
									core.Show{When: func() bool { return homeMultiHost(app) }, Then: func(cx *core.Scope) core.Node {
										return shellkit.HostBadge(cx, "home-alert-host-"+key, func() string {
											name, _ := homeHostIdentity(app, alert().HostID)
											return name
										}, func() string {
											_, color := homeHostIdentity(app, alert().HostID)
											return color
										})
									}},
								},
							},
							core.Text{TestID: "home-alert-text-" + key, ContentFunc: func() string { return alert().Detail(cx) }, MaxLines: 2, Style: core.Style{FontSize: 12.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
						},
					},
				},
			},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink}, Children: actions},
		},
	}
}
