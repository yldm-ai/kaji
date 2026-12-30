package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// appUpdateShown reports whether an update of the app itself has something to say (tracked).
func appUpdateShown(app *state.AppState) bool {
	return app.AppUpdate.Current.Get().Phase != state.AppUpdateNone
}

// appUpdateNotice shows the version the app is about to restart into, with a button that does it now, or the one that did not work. Unlike the daemon's update it needs no question first: the sessions go on.
func appUpdateNotice(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	u := app.AppUpdate
	return core.Show{
		When: func() bool { return appUpdateShown(app) },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			phase := func() state.AppUpdatePhase { return u.Current.Get().Phase }
			failed := func() bool { return phase() == state.AppUpdateFailed }
			tone := func() core.Color {
				if failed() {
					return theme.StatusDanger(cx.Dark())
				}
				return theme.DotRunning(cx.Dark())
			}
			return core.View{
				TestID: "app-update-notice",
				Style: core.Style{
					Margin:       core.Symmetric(6, 8),
					Padding:      core.Edges{Top: 8, Bottom: 8, Left: 10, Right: 4},
					CornerRadius: 10,
					BorderWidth:  1,
					Gap:          4,
					FlexShrink:   core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: ui.Alpha(tone(), 0.10), BorderColor: ui.Alpha(tone(), 0.35)}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7},
						Children: []core.Node{
							core.Show{
								When: failed,
								Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.TriangleAlert, 14, tone) },
								Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.RefreshCw, 14, tone) },
							},
							core.Text{
								TestID: "app-update-title",
								ContentFunc: func() string {
									if failed() {
										return locales.AppUpdateFailed(cx, core.App().Name, u.Current.Get().To)
									}
									return locales.AppUpdateReady(cx, core.App().Name, u.Current.Get().To)
								},
								Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
							},
							core.Show{
								When: failed,
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "app-update-dismiss",
										Icon:      lucide.X,
										LabelFunc: func() string { return locales.DaemonUpdateDismiss(cx) },
										OnPress:   func() { u.Dismiss(); onDismiss() },
									}
								},
							},
						},
					},
					core.Text{
						TestID: "app-update-detail",
						ContentFunc: func() string {
							switch {
							case failed():
								return locales.AppUpdateKept(cx, core.App().Version)
							case phase() == state.AppUpdateInstalling:
								return locales.AppUpdateRestarting(cx)
							case u.InUse():
								return locales.AppUpdateInUse(cx)
							}
							return locales.AppUpdateWhenAway(cx)
						},
						Style:     core.Style{FontSize: 11.5, Padding: core.Edges{Left: 21, Right: 6}},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.Show{
						When: func() bool { return phase() == state.AppUpdateReady },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 15, Top: 2}},
								Children: []core.Node{
									motion.Action{
										TestID:   "app-update-restart-now",
										TextFunc: func() string { return locales.DaemonUpdateRestartNow(cx) },
										Icon:     lucide.RotateCw,
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { onDismiss(); u.Install() },
									},
								},
							}
						},
					},
				},
			}
		},
	}
}
