package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const titleBarHeight core.Points = 38

func barHeight(cx *core.Scope) core.Points { return max(titleBarHeight, desktop.TitleBar(cx).Top) }

// titleBar shares its row with the window's own buttons: the sidebar and history at the left, the command center in the middle and the panels of the workspace at the right.
func titleBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	toggle := func(id string, icon func() *core.SVG, label func(*core.Scope) string, shortcut string, on func() bool, flip func()) core.Node {
		return motion.IconButton{TestID: id, Icon: icon, Size: 28, IconSize: 16, LabelFunc: func() string { return label(cx) }, Tooltip: shortcuts.Tooltip(cx, app, shortcut), Selected: on, OnPress: flip}
	}
	side := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	inWorkspace := func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }
	return core.View{TestID: "workbench-titlebar",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			bar := desktop.TitleBar(cx)
			return core.Style{Height: core.Pt(barHeight(cx)), Padding: core.Edges{Left: bar.Left + 8, Right: bar.Right + 8}, Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.View{Style: side, Children: []core.Node{
				// Settings has the list of its pages in the sidebar's place.
				core.Show{When: func() bool { return app.ActiveNav.Get() != state.NavSettings }, Then: func(*core.Scope) core.Node {
					return toggle("btn-toggle-sidebar", lucide.PanelLeft, locales.SidebarToggle, "sidebar.toggle.left", app.DesktopTasksShown, app.ToggleTasks)
				}},
				shellkit.HistoryButtons(cx, app),
			}},
			motion.Button{TestID: "workbench-command", LabelFunc: func() string { return locales.CommandCenter(cx) }, OnPress: func(core.PressEvent) { app.CommandOpen.Set(true) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 7, Width: core.Pct(36), MaxWidth: core.Pt(460), Height: core.Pt(26), CornerRadius: 7, BorderWidth: 1, Padding: core.Symmetric(0, 10)},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Field(), BorderColor: colors.Line()} },
				Children: []core.Node{
					theme.Icon(lucide.Search, 13, colors.Muted),
					core.Text{ContentFunc: func() string { return locales.SearchEverywhere(cx) }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
					core.Text{ContentFunc: func() string { return shortcuts.Display(cx, app.Shell.ShortcutCombo("command-center.toggle")) }, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Faint)},
				}},
			core.View{Style: side.Merge(core.Style{JustifyContent: core.JustifyEnd}), Children: []core.Node{
				core.Show{When: inWorkspace, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						toggle("workbench-review", lucide.GitCompare, locales.PaneSplitReview, "split.review", func() bool { return app.PaneOpen(state.PaneDiff) }, func() { app.Shell.TogglePane(state.PaneDiff) }),
						toggle("workbench-terminal", lucide.PanelBottom, locales.TerminalToolWindow, "terminal.dock", app.DockVisible, func() { app.Shell.ToggleTerminalDock() }),
						toggle("workbench-files", lucide.PanelRight, locales.ExplorerToggle, "sidebar.toggle.right", app.ExplorerOpen.Get, func() { app.ExplorerOpen.Update(func(open bool) bool { return !open }) }),
					}
				}},
			}},
		}}
}
