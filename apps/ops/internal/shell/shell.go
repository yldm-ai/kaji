package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/automation"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/ops"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/pilot"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

var Client = desktop.Client{
	Client: state.Client{Name: "ops", OwnReleases: true},
	Title:  "Kaji Ops", Theme: theme.DesktopTheme, TitleBarHeight: desktop.TitleBarHeight,
	Limits: core.WindowConstraints{MinWidth: 880, MinHeight: 640},
	Layout: func(cx *core.Scope, app *state.AppState) desktop.Surface {
		query := focus.WorkspaceQuery(cx, app)
		return desktop.Views(cx, app, "Ops", 0, []*desktop.Tool{
			{ID: "ops", Icon: lucide.Activity, Title: locales.FocusComputers, Home: state.NavFleet, Page: func(cx *core.Scope, a *state.AppState) core.Node { return ops.Page(cx, a, query) }},
			{ID: "automation", Icon: lucide.Workflow, Title: locales.NavAutomations, Home: state.NavAutomations, Page: automation.New(cx).Page},
			{ID: "pilot", Icon: lucide.Zap, Title: locales.QuickTask, Home: state.NavHome, Page: pilot.New(cx).Page, BackgroundTasks: true},
		})
	},
}
