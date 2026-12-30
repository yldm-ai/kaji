package shellkit

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
)

type tool struct {
	id   string
	icon func() *core.SVG
	name func(*core.Scope) string
}

// tools lists what can be hidden, in the order and the groups in which it shows: the tool bar, its More menu, and a workspace's panes. Home, the search and Settings always show, and so does a workspace's chat.
func tools(cx *core.Scope, app *state.AppState) [][]tool {
	more := []tool{
		{state.ToolImportSession, lucide.ClockFading, locales.ImportSessionTitle},
		{state.ToolRemoteDesktop, lucide.Monitor, locales.NavRemoteDesktop},
	}
	if app.Cloudflare != nil {
		more = append(more, tool{state.ToolCloudflare, lucide.Cloud, func(*core.Scope) string { return "Cloudflare" }})
	}
	var panes []tool
	for _, k := range []state.PaneKind{state.PaneDesign, state.PaneDiff, state.PaneGit, state.PaneEditor, state.PaneTerminal, state.PaneBrowser, state.PaneScripts, state.PaneRepository, state.PaneDeploy} {
		icon, label := PaneMeta(cx, k)
		panes = append(panes, tool{state.PaneTool(k), icon, func(*core.Scope) string { return label() }})
	}
	places := []tool{{string(state.NavProjects), lucide.BookOpen, locales.NavProjects}}
	if app.Workbench() {
		places = append(places, tool{string(state.NavPulls), lucide.GitPullRequest, locales.PullsTitle}, tool{string(state.NavTasks), lucide.SquareKanban, locales.TaskBoardTitle})
	}
	if app.OffersStudio() {
		places = append(places, tool{string(state.NavStudio), lucide.Gamepad2, locales.NavStudio})
	}
	places = append(places,
		tool{string(state.NavFleet), lucide.Telescope, locales.NavFleet},
		tool{string(state.NavBotHub), lucide.Crown, locales.BotsSectionTitle},
		tool{string(state.NavAutomations), lucide.Timer, locales.NavAutomations},
		tool{state.ToolTerminalDock, lucide.SquareTerminal, locales.TerminalToolWindow},
	)
	// Kaji Desktop has no button for it, only the menu and its shortcut.
	if !app.Workbench() {
		places = append(places, tool{state.ToolFocusMode, lucide.Maximize, locales.ShellFocusMode})
	}
	return [][]tool{places, more, panes}
}

var hideableToolIDs = [...]string{
	string(state.NavProjects),
	string(state.NavPulls),
	string(state.NavTasks),
	string(state.NavStudio),
	string(state.NavFleet),
	string(state.NavBotHub),
	string(state.NavAutomations),
	state.ToolTerminalDock,
	state.ToolFocusMode,
	state.ToolImportSession,
	state.ToolRemoteDesktop,
	"pane.design",
	"pane.diff",
	"pane.git",
	"pane.editor",
	"pane.terminal",
	"pane.browser",
	"pane.scripts",
	"pane.repository",
	"pane.deploy",
}

// HiddenTools counts what this build has and the user hid (tracked).
func HiddenTools(cx *core.Scope, app *state.AppState) int {
	hidden := app.Shell.HiddenTools.Get()
	if len(hidden) == 0 {
		return 0
	}
	n := 0
	for _, id := range hideableToolIDs {
		if slices.Contains(hidden, id) {
			n++
		}
	}
	if app.Cloudflare != nil && slices.Contains(hidden, state.ToolCloudflare) {
		n++
	}
	return n
}

// ToolChecks are the menu items that choose what the tool bar and the menus show. The menu stays open, as one rarely hides a single tool.
func ToolChecks(cx *core.Scope, app *state.AppState) []core.Node {
	var out []core.Node
	for i, group := range tools(cx, app) {
		if i > 0 {
			out = append(out, ui.MenuSeparator{})
		}
		for _, t := range group {
			out = append(out, motion.MenuItem{
				TestID: "tool-check-" + t.id, TextFunc: func() string { return t.name(cx) }, Icon: t.icon, NoCloseOnSelect: true,
				Checked:  func() bool { return app.Shell.ToolShown(t.id) },
				OnSelect: func() { app.Shell.ToggleTool(t.id) },
			})
		}
	}
	return out
}
