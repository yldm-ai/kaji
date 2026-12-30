package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Client is what a client for computers states about itself. The window, its menus, the tray, notifications and links are the same for all of them (Root).
type Client struct {
	state.Client
	Title           string // of the window, after the name of what it shows
	Limits          core.WindowConstraints
	TitleBarHeight  core.Points
	Theme           func(variant string) *core.Theme
	Layout          func(*core.Scope, *state.AppState) Surface
	BackgroundTasks bool // hide the quick panel after dispatch and leave the result with the session
	Workbench       bool // the pages are laid out as an editor's (AppState.UseWorkbench)
	CompanySetup    bool // the first run asks about the user's company, as soon as the host says whether it has one
	News            bool // a new section of the changelog opens "What's new" by itself
}

// minWidth keeps the task list and two 280-point panes visible. Files and Ports move into the sheet when the panel no longer fits.
const minWidth core.Points = sidebarWidth + 2*280

// ADE is Kaji Desktop, for writing code with agents.
var ADE = Client{
	Title:          "Kaji Desktop",
	Limits:         core.WindowConstraints{MinWidth: minWidth},
	TitleBarHeight: TitleBarHeight,
	Theme:          theme.DesktopTheme,
	Layout:         standalone,
	Workbench:      true,
	News:           true,
}
