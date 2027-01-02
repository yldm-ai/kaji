package desktop

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	native "github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/applog"
	"github.com/yldm-ai/kaji/apps/internal/system/uiserver"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"os"
)

// Run starts c against the daemon of this computer, in a window of the given size until the user has chosen another.
func Run(c Client, width, height core.Points) {
	if sshtunnel.AnswerSSH() || office.AnswerFormulas() {
		return
	}
	nsgo.Run(func(cx *core.Scope) {
		applog.Start()
		uiserver.Start(cx)
		native.SetMainWindowFrame(cx, state.SavedWindowFrame(cx))
		nsgo.SetMainView(cx, func(cx *core.Scope) core.Node {
			return RootWithOptions(cx, c, state.BootOptions{AutoStartLocal: true, DaemonURL: os.Getenv("KAJI_DAEMON_URL")})
		})
	}, nsgo.WindowSize(width, height), nsgo.WindowTitleBar(core.TitleBarHidden, c.TitleBarHeight), nsgo.WindowConstraints(c.Limits))
}

// Views keeps the product navigation in the title bar. Opening a destination keeps a way back to its originating view.
func Views(cx *core.Scope, app *state.AppState, name string, start int, views []*Tool) Surface {
	first := views[start]
	w := &toolWindow{tools: views, destination: core.NewSignal(cx, false), active: core.NewSignal(cx, first)}
	app.ActiveNav.Set(first.Home)
	openStudioApp(cx, app)
	reveal := func() {
		nav := app.ActiveNav.GetUntracked().Canonical()
		if nav == state.NavSettings {
			return
		}
		w.destination.Set(!core.Untracked(cx, func() bool { return w.active.Get().at(app, nav) }))
	}
	// Back at the view, what it opens next is its own again.
	cx.Effect(func() {
		if w.active.Get().at(app, app.ActiveNav.Get().Canonical()) {
			w.destination.Set(false)
		}
	})
	return Surface{
		Content: core.Dynamic(func(cx *core.Scope) core.Node {
			current := w.active.Get()
			return core.Untracked(cx, func() core.Node {
				return w.page(cx, app, current, w.tabs(cx, app, name, current))
			})
		}),
		Overlay: core.Group{}, Visible: func() bool { return true },
		Reveal:          reveal,
		OpenDesk:        func(nav state.NavSection) { cx.Batch(func() { app.ActiveNav.Set(nav); reveal() }) },
		BannerHeight:    func() core.Points { return barHeight(cx) - native.TitleBar(cx).Top },
		BackgroundTasks: func() bool { return w.active.GetUntracked().BackgroundTasks },
	}
}

func (w *toolWindow) tabs(cx *core.Scope, app *state.AppState, name string, current *Tool) core.Node {
	colors := ui.ColorsOf(cx)
	tabs := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(0, 9), Margin: core.Edges{Right: 9}}, Children: []core.Node{
		theme.KajiMark{Size: 21, TestID: "product-mark"}, theme.Text(name, 15, ui.Semibold, colors.Text),
	}}}
	for _, view := range w.tools {
		selected := func() bool { return current == view && w.shows(app, view) }
		title := func() string { return view.Title(cx) }
		tint := func() core.Color {
			if selected() {
				return colors.Accent()
			}
			return colors.Muted()
		}
		tabs = append(tabs, motion.Button{
			TestID: "tool-open-" + view.ID, LabelFunc: title, Selected: selected,
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(30), Padding: core.Symmetric(0, 10), Gap: 6, CornerRadius: 7},
			StyleFunc: func() core.Style {
				style := core.Style{Hover: &core.Style{Background: colors.Hover()}}
				if selected() {
					style.Background = colors.Now().Selection
				}
				return style
			},
			OnPress: func(core.PressEvent) {
				cx.Batch(func() { app.ActiveNav.Set(view.Home); w.destination.Set(false); w.active.Set(view) })
			},
			Children: []core.Node{theme.Icon(view.Icon, 16, tint), theme.Textf(title, 13, ui.Medium, tint)},
		})
	}
	return core.View{TestID: "client-views", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3}, Children: tabs}
}
