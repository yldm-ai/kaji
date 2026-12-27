package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var agentIdleChoices = []int{5, protocol.DefaultAgentIdleMinutes, 30, 60, 240}

// agentIdleRow picks how long the connected daemon keeps the process of an agent that has nothing to do.
func agentIdleRow(cx *core.Scope, app *state.AppState) core.Node {
	old := func() bool { return !app.ServerInfo.Get().Features.AgentIdle }
	minutes := func() int {
		if old() {
			return protocol.DefaultAgentIdleMinutes
		}
		return app.DaemonConfig.Get().AgentIdleMinutes
	}
	return settingItem(cx, app, "daemon.agent-idle", motion.FormRow{
		TitleFunc:  func() string { return locales.SettingsAgentIdle(cx) },
		DetailFunc: func() string { return locales.SettingsAgentIdleDesc(cx) },
		Control: motion.Select[int]{
			TestID:    "settings-agent-idle",
			LabelFunc: func() string { return locales.SettingsAgentIdle(cx) },
			Value:     minutes,
			Disabled:  old,
			OptionsFunc: func() []ui.Option[int] {
				never := ui.Option[int]{Value: 0, Label: locales.SettingsAgentIdleNever(cx)}
				current := minutes()
				if current == 0 {
					current = protocol.DefaultAgentIdleMinutes
				}
				return append(limitOptions(agentIdleChoices, current, func(v int) string { return locales.SettingsLimitsMinutes(cx, v) }), never)
			},
			OnChange: func(v int) {
				app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.AgentIdleMinutes = v }, nil)
			},
		},
	})
}
