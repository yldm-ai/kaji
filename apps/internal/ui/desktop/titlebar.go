package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	deskworkspace "github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// TitleBarHeight is the height of Kaji Desktop's title bar. Its windows open with it, so that the system centers its own buttons on the bar's.
const TitleBarHeight core.Points = 48

func barHeight(cx *core.Scope) core.Points { return max(TitleBarHeight, desktop.TitleBar(cx).Top) }

// Workspace actions share the native title bar. Search stays one click away on every page.
func titleBar(cx *core.Scope, app *state.AppState, picker core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	toggle := func(id string, icon func() *core.SVG, label func(*core.Scope) string, shortcut string, on func() bool, flip func()) core.Node {
		return motion.IconButton{TestID: id, Icon: icon, Size: 28, IconSize: 16, LabelFunc: func() string { return label(cx) }, Tooltip: shortcuts.Tooltip(cx, app, shortcut), Selected: on, OnPress: flip}
	}
	side := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, FlexShrink: core.NoShrink}
	inWorkspace := func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspace() != nil }
	balance := func() core.Style {
		if inWorkspace() {
			return core.Style{}
		}
		return core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	}
	search := func() { app.CommandOpen.Set(true) }
	unlessHidden := func(tool string, open func() bool, node core.Node) core.Node {
		return core.Show{When: func() bool { return app.Shell.ToolShown(tool) || open() }, Then: func(*core.Scope) core.Node { return node }}
	}
	reviewOpen := func() bool { return app.PaneOpen(state.PaneDiff) }
	return core.View{TestID: "workbench-titlebar",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			bar := desktop.TitleBar(cx)
			return core.Style{Height: core.Pt(barHeight(cx)), Padding: core.Edges{Left: bar.Left + 8, Right: bar.Right + 8}, Background: colors.Background(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.View{Style: side, StyleFunc: balance, Children: []core.Node{
				core.Show{When: func() bool { return cx.Env().Window().Width >= 940 && !inWorkspace() }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(0, 8), Margin: core.Edges{Right: 6}}, Children: []core.Node{
						theme.KajiMark{Size: 21, TestID: "sidebar-brand-mark"},
						theme.Text("Kaji", 15, ui.Semibold, colors.Text),
					}}
				}},
				core.Show{When: func() bool { return app.ActiveNav.Get() != state.NavSettings }, Then: func(*core.Scope) core.Node {
					return toggle("btn-toggle-sidebar", lucide.PanelLeft, locales.SidebarToggle, "sidebar.toggle.left", app.DesktopTasksShown, app.ToggleTasks)
				}},
				shellkit.HistoryButtons(cx, app),
				picker,
			}},
			core.Show{When: inWorkspace, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					motion.IconButton{TestID: "workbench-command", Icon: lucide.Search, Size: 28, IconSize: 16, LabelFunc: func() string { return locales.CommandCenter(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "command-center.toggle"), OnPress: search},
					core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{deskworkspace.DesktopHeader(cx, app)}},
				}
			}, Else: func(cx *core.Scope) core.Node {
				return motion.Button{TestID: "workbench-command", LabelFunc: func() string { return locales.CommandCenter(cx) }, OnPress: func(core.PressEvent) { search() },
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Width: core.Pct(36), MaxWidth: core.Pt(510), Height: core.Pt(31), CornerRadius: 8, BorderWidth: 1, Padding: core.Symmetric(0, 10)},
					StyleFunc: func() core.Style { return core.Style{Background: colors.Field(), BorderColor: colors.Line()} },
					Children: []core.Node{
						theme.Icon(lucide.Search, 13, colors.Muted),
						core.Text{ContentFunc: func() string { return locales.SearchEverywhere(cx) }, MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
						core.View{Style: core.Style{Padding: core.Symmetric(1, 5), CornerRadius: 4, BorderWidth: 1, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Border()} }, Children: []core.Node{
							theme.Textf(func() string { return shortcuts.Display(cx, app.Shell.ShortcutCombo("command-center.toggle")) }, 11, ui.Medium, colors.Muted),
						}},
					}}
			}},
			core.View{Style: side.Merge(core.Style{JustifyContent: core.JustifyEnd}), StyleFunc: balance, Children: []core.Node{
				core.Show{When: inWorkspace, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						unlessHidden(state.ToolFocusMode, app.Shell.FocusMode.Get, toggle("workbench-focus", lucide.Maximize, locales.ShellFocusMode, "view.toggle.focus", app.Shell.FocusMode.Get, app.Shell.ToggleFocusMode)),
						unlessHidden(state.PaneTool(state.PaneDiff), reviewOpen, toggle("workbench-review", lucide.GitCompare, locales.PaneSplitReview, "split.review", reviewOpen, func() { app.Shell.TogglePane(state.PaneDiff) })),
						unlessHidden(state.ToolTerminalDock, app.DockVisible, toggle("workbench-terminal", lucide.PanelBottom, locales.TerminalToolWindow, "terminal.dock", app.DockVisible, func() { app.Shell.ToggleTerminalDock() })),
						toggle("workbench-files", lucide.PanelRight, locales.ExplorerToggle, "sidebar.toggle.right", app.ExplorerOpen.Get, func() { app.ExplorerOpen.Update(func(open bool) bool { return !open }) }),
					}
				}},
			}},
		}}
}
