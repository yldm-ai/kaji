package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/canvas"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/chat"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/coordinator"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/flow"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/inbox"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

var Client = desktop.Client{
	Client: state.Client{Name: "muse", OwnReleases: true},
	Title:  "Kaji Muse", Theme: theme.DesktopTheme, TitleBarHeight: desktop.TitleBarHeight,
	Limits: core.WindowConstraints{MinWidth: 1020, MinHeight: 640},
	Layout: func(cx *core.Scope, app *state.AppState) desktop.Surface {
		board := flow.NewBoard(cx)
		return desktop.Views(cx, app, "Muse", 1, []*desktop.Tool{
			{ID: "chat", Icon: lucide.UsersRound, Title: locales.StudioTeam, Home: state.NavBotHub, Page: chat.Page},
			{ID: "coordinator", Icon: lucide.MessagesSquare, Title: locales.PluginsChatTitle, Home: state.NavWorkspace, Page: coordinator.Page, Keeps: coordinator.Keeps, OwnSettings: true},
			{ID: "inbox", Icon: lucide.Inbox, Title: locales.StudioDeskInbox, Home: state.NavHome, Page: inbox.New(cx).Page},
			{ID: "flow", Icon: lucide.Kanban, Title: locales.FlowBoard, Home: state.NavFleet, Page: board.Page, Keeps: board.Keeps},
			{ID: "canvas", Icon: lucide.Network, Title: locales.PaneCanvas, Home: state.NavHome, Page: canvas.Page},
		})
	},
}
