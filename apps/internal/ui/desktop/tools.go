package desktop

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/arena"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/review"

	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Tool is a view hosted by a desktop client. The client supplies its own selection of views.
type Tool struct {
	ID              string
	Icon            func() *core.SVG
	Title           func(*core.Scope) string
	Home            state.NavSection
	Page            func(*core.Scope, *state.AppState) core.Node
	Keeps           func(state.NavSection) bool // Reports whether the view shows a page in its own layout, tracked. Nil keeps none.
	OwnSettings     bool
	BackgroundTasks bool
}

// at reports whether nav is where the view itself is, tracked: its own page, home, or the workspace while none is selected.
func (t *Tool) at(app *state.AppState, nav state.NavSection) bool {
	if nav == state.NavWorkspace {
		return app.SelectedWorkspaceID.Get() == ""
	}
	return nav == t.Home || nav == state.NavHome
}

func newToolWindow(cx *core.Scope, app *state.AppState) *toolWindow {
	return &toolWindow{active: core.NewSignal[*Tool](cx, nil), tools: []*Tool{
		{ID: "arena", Icon: lucide.Trophy, Title: locales.FleetLaunchArena, Home: state.NavFleet, Page: arena.Page},
		{ID: "review", Icon: lucide.GitPullRequest, Title: locales.ShipReview, Home: state.NavPulls, Page: review.New(cx, app).Page},
	}}
}

// The picker belongs to this window. All tools use the same connection and selection.
type toolWindow struct {
	tools       []*Tool
	active      *core.Signal[*Tool]
	before      state.NavSection
	destination *core.Signal[bool]
}

func (w *toolWindow) menu(cx *core.Scope, app *state.AppState, current *Tool) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	title := func() string {
		if current != nil {
			return current.Title(cx)
		}
		return locales.MenuView(cx)
	}
	icon := lucide.LayoutDashboard
	if current != nil {
		icon = current.Icon
	}
	var rows []core.Node
	for _, tool := range w.tools {
		rows = append(rows, motion.MenuItem{
			TestID: "tool-open-" + tool.ID, TextFunc: func() string { return tool.Title(cx) }, Icon: tool.Icon,
			Checked: func() bool { return current == tool },
			OnSelect: func() {
				if current == tool {
					return
				}
				if current == nil {
					w.before = app.ActiveNav.GetUntracked()
				}
				w.active.Set(tool)
				app.ActiveNav.Set(tool.Home)
			},
		})
	}
	return motion.Menu{
		TestID: "workbench-views", LabelFunc: title, Open: open.Get,
		OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		Face: motion.MenuFace{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5, Height: core.Pt(28), Padding: core.Symmetric(0, 6), CornerRadius: 6},
			Children: []core.Node{
				theme.Icon(icon, 16, colors.Text),
				core.Show{When: func() bool {
					return current != nil || cx.Env().Window().Width >= 1100 && app.ActiveNav.Get() != state.NavWorkspace
				}, Then: func(cx *core.Scope) core.Node { return theme.Textf(title, 13, ui.Medium, colors.Text) }},
				theme.Icon(lucide.ChevronDown, 12, colors.Muted),
			},
		},
		Children: rows,
	}
}

// shows reports whether the window shows tool itself and not a page that was opened from it, tracked.
func (w *toolWindow) shows(app *state.AppState, tool *Tool) bool {
	nav := app.ActiveNav.Get().Canonical()
	if tool.at(app, nav) {
		return true
	}
	return tool.Keeps != nil && tool.Keeps(nav) && (w.destination == nil || !w.destination.Get())
}

func (w *toolWindow) page(cx *core.Scope, app *state.AppState, tool *Tool, picker core.Node) core.Node {
	motion.Flat.Provide(cx, func() bool { return true })
	colors := ui.ColorsOf(cx)
	atHome := func() bool { return w.shows(app, tool) }
	bar := core.View{
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			bar := desktop.TitleBar(cx)
			return core.Style{Height: core.Pt(barHeight(cx)), Padding: core.Edges{Left: bar.Left + 8, Right: bar.Right + 8}, Background: colors.Background(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			picker, core.View{Style: ui.FillRest},
			core.Show{When: func() bool { return !atHome() && app.ActiveNav.Get() != state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "focus-back", Icon: lucide.ArrowLeft, Size: 28, LabelFunc: func() string { return locales.BrowserBack(cx) }, OnPress: func() {
					cx.Batch(func() {
						app.ActiveNav.Set(tool.Home)
						if w.destination != nil {
							w.destination.Set(false)
						}
					})
				}}
			}},

			core.Show{When: func() bool { return !tool.OwnSettings && app.ActiveNav.Get() != state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "focus-settings", Icon: lucide.Settings, Size: 28, LabelFunc: func() string { return locales.NavSettings(cx) }, OnPress: func() { app.ActiveNav.Set(state.NavSettings) }}
			}},
			core.Show{When: func() bool { return w.destination == nil }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "tool-close", Icon: lucide.X, Size: 28, LabelFunc: func() string { return locales.ShellBack(cx) }, OnPress: func() {
					app.ActiveNav.Set(w.before)
					w.active.Set(nil)
				}}
			}},
		},
	}
	return core.View{TestID: "tool-page-" + tool.ID, Style: ui.FillRest, StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		bar, hostNotice(cx, app), core.Show{When: atHome, Then: func(cx *core.Scope) core.Node { return tool.Page(cx, app) }, Else: func(cx *core.Scope) core.Node { return Destination(cx, app) }},
	}}
}

// hostNotice says why the computer does not answer, and offers what may bring it back. The console says so in its sidebar, which a view does not show, and a view that waits for the computer looks like one without any work.
func hostNotice(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	problem := func() string { return shellkit.ConnProblem(cx, app) }
	return core.Show{When: func() bool { return problem() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "tool-host-problem", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(8, 18), FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{
			core.Text{ContentFunc: problem, MaxLines: 3, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Danger)},
			motion.Action{TestID: "tool-host-retry", Icon: lucide.RefreshCw, Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { label, _ := shellkit.ConnRemedy(cx, app); return label }, OnPress: func() {
				var run func()
				cx.Untrack(func() { _, run = shellkit.ConnRemedy(cx, app) })
				run()
			}},
		}}
	}}
}
