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
func PaneTool(k PaneKind) string { return "pane." + string(k) }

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
