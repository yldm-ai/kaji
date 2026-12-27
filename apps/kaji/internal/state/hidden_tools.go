package state

import "slices"

// These name what can be taken out of the tool bar and the menus, together with the names of the places (NavSection) and of the panes (PaneTool). They are saved, so a name never changes its meaning.
const (
	ToolTerminalDock  = "terminal-dock"
	ToolFocusMode     = "focus-mode"
	ToolImportSession = "import-session"
	ToolRemoteDesktop = "remote-desktop"
	ToolCloudflare    = "cloudflare"
)

// PaneTool is the name by which a workspace's pane is hidden.
func PaneTool(k PaneKind) string {
	switch k {
	case PaneChat:
		return "pane.chat"
	case PaneDesign:
		return "pane.design"
	case PaneDiff:
		return "pane.diff"
	case PaneGit:
		return "pane.git"
	case PaneEditor:
		return "pane.editor"
	case PaneTerminal:
		return "pane.terminal"
	case PaneBrowser:
		return "pane.browser"
	case PaneScripts:
		return "pane.scripts"
	case PaneRepository:
		return "pane.repository"
	case PaneDeploy:
		return "pane.deploy"
	case PaneCanvas:
		return "pane.canvas"
	default:
		return "pane." + string(k)
	}
}

// ToolShown reports whether the user left a tool in the tool bar and the menus (tracked). A hidden one keeps its data and its work, and the command center and its shortcut still open it.
func (sh *ShellUIState) ToolShown(tool string) bool {
	return !slices.Contains(sh.HiddenTools.Get(), tool)
}

// ToggleTool takes a tool out of the tool bar and the menus, or puts it back.
func (sh *ShellUIState) ToggleTool(tool string) {
	_ = sh.HiddenTools.Update(func(hidden []string) []string {
		if slices.Contains(hidden, tool) {
			return slices.DeleteFunc(slices.Clone(hidden), func(h string) bool { return h == tool })
		}
		return append(slices.Clone(hidden), tool)
	})
}
