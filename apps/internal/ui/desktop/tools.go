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
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/automation"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/canvas"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/chat"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/coordinator"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/flow"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/inbox"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/ops"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/pilot"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/review"

	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

type desktopTool struct {
	id    string
	icon  func() *core.SVG
	title func(*core.Scope) string
	home  state.NavSection
	page  func(*core.Scope, *state.AppState) core.Node
}

func newToolWindow(cx *core.Scope) *toolWindow {
	return &toolWindow{active: core.NewSignal[*desktopTool](cx, nil), tools: []*desktopTool{
		{"chat", lucide.UsersRound, locales.StudioTeam, state.NavBotHub, chat.Page},
		{"coordinator", lucide.MessagesSquare, locales.CoordinatorMain, state.NavWorkspace, coordinator.Page},
		{"inbox", lucide.Inbox, locales.StudioDeskInbox, state.NavHome, inbox.Page},
		{"pilot", lucide.Zap, locales.QuickTask, state.NavHome, pilot.Page},
		{"flow", lucide.Kanban, locales.FlowBoard, state.NavFleet, flow.Reviews{}.Page},
		{"canvas", lucide.Network, locales.PaneCanvas, state.NavHome, canvas.Page},
		{"arena", lucide.Trophy, locales.FleetLaunchArena, state.NavFleet, arena.Page},
		{"review", lucide.GitPullRequest, locales.ShipReview, state.NavPulls, review.Page},
		{"automation", lucide.Workflow, locales.NavAutomations, state.NavAutomations, automation.Page},
		{"ops", lucide.Activity, locales.FocusComputers, state.NavFleet, ops.Page},
	}}
}

// The picker belongs to this window. All tools use the same connection and selection.
type toolWindow struct {
	tools  []*desktopTool
	active *core.Signal[*desktopTool]
	before state.NavSection
}

func (w *toolWindow) menu(cx *core.Scope, app *state.AppState, current *desktopTool) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	title := func() string {
		if current != nil {
			return current.title(cx)
		}
		return locales.MenuView(cx)
	}
	icon := lucide.LayoutDashboard
	if current != nil {
		icon = current.icon
	}
	var rows []core.Node
	for _, tool := range w.tools {
		if tool.id == "flow" || tool.id == "automation" {
			rows = append(rows, ui.MenuSeparator{})
		}
		rows = append(rows, motion.MenuItem{
			TestID: "tool-open-" + tool.id, TextFunc: func() string { return tool.title(cx) }, Icon: tool.icon,
			Checked: func() bool { return current == tool },
			OnSelect: func() {
				if current == tool {
					return
				}
				if current == nil {
					w.before = app.ActiveNav.GetUntracked()
				}
				w.active.Set(tool)
				app.ActiveNav.Set(tool.home)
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

func (w *toolWindow) page(cx *core.Scope, app *state.AppState, tool *desktopTool, picker core.Node) core.Node {
	motion.Flat.Provide(cx, func() bool { return true })
	colors := ui.ColorsOf(cx)
	atHome := func() bool {
		// The board and side chats keep their own navigation when a session opens.
		if tool.id == "flow" || tool.id == "coordinator" {
			return true
		}
		nav := app.ActiveNav.Get()
		return nav == tool.home || nav == state.NavHome || nav == state.NavWorkspace && app.SelectedWorkspaceID.Get() == ""
	}
	bar := core.View{
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			bar := desktop.TitleBar(cx)
			return core.Style{Height: core.Pt(barHeight(cx)), Padding: core.Edges{Left: bar.Left + 8, Right: bar.Right + 8}, Background: colors.Background(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.Show{When: func() bool { return !atHome() && app.ActiveNav.Get() != state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "focus-back", Icon: lucide.ArrowLeft, Size: 28, LabelFunc: func() string { return locales.BrowserBack(cx) }, OnPress: func() { app.ActiveNav.Set(tool.home) }}
			}},
			picker, core.View{Style: ui.FillRest},
			core.Show{When: func() bool { return tool.id != "coordinator" && app.ActiveNav.Get() != state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "focus-settings", Icon: lucide.Settings, Size: 28, LabelFunc: func() string { return locales.NavSettings(cx) }, OnPress: func() { app.ActiveNav.Set(state.NavSettings) }}
			}},
			motion.IconButton{TestID: "tool-close", Icon: lucide.X, Size: 28, LabelFunc: func() string { return locales.ShellBack(cx) }, OnPress: func() {
				app.ActiveNav.Set(w.before)
				w.active.Set(nil)
			}},
		},
	}
	return core.View{TestID: "tool-page-" + tool.id, Style: ui.FillRest, StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		bar, core.Show{When: atHome, Then: func(cx *core.Scope) core.Node { return tool.page(cx, app) }, Else: func(cx *core.Scope) core.Node { return Destination(cx, app) }},
	}}
}
