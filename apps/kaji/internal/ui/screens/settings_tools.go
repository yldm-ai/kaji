package screens

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// toolsSetting chooses what the tool bar and the menus show, as a right-click on the tool bar does.
func toolsSetting(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	return motion.FormRow{
		TitleFunc: func() string { return locales.SettingsTools(cx) },
		Control: motion.Menu{
			TestID:       "settings-tools",
			LabelFunc:    func() string { return locales.SettingsTools(cx) },
			Open:         open.Get,
			OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
			Face: HomeChip(cx, "settings-tools-hidden", lucide.LayoutGrid, func() string {
				if n := shellkit.HiddenTools(cx, app); n > 0 {
					return locales.SettingsToolsHidden(cx, strconv.Itoa(n))
				}
				return locales.SettingsToolsAll(cx)
			}),
			Children: shellkit.ToolChecks(cx, app),
		},
	}
}
