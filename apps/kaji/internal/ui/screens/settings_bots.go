package screens

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func settingsBots(cx *core.Scope, app *state.AppState) core.Node {
	return hostSettings(cx, app,
		motion.FormSection{
			TitleFunc: sectionTitle(cx, locales.BotsSettingsTitle),
			Children: []core.Node{
				settingItem(cx, app, "bots.enabled", motion.FormRow{
					TitleFunc:  func() string { return locales.BotsSettingsEnable(cx) },
					DetailFunc: func() string { return locales.BotsSettingsEnableDetail(cx) },
					Control: motion.Switch{
						TestID:  "settings-bots-enabled-switch",
						Checked: func() bool { return app.DaemonConfig.Get().Bots.EffectiveEnabled() },
						OnChange: func(enabled bool) {
							app.Bots.SaveBotsConfig(func(c *protocol.BotsConfig) {
								c.Disabled = !enabled
							})
						},
					},
				}),
				settingItem(cx, app, "bots.primary", motion.FormRow{
					TitleFunc:  func() string { return locales.BotsSettingsPrimaryBot(cx) },
					DetailFunc: func() string { return locales.BotsPrimarySwitchDetail(cx) },
					Control: motion.Select[string]{
						TestID: "settings-bots-primary-select",
						Value: func() string {
							if p := app.Bots.PrimaryBot(); p != nil {
								return p.ID
							}
							return app.DaemonConfig.Get().Bots.PrimaryBotID
						},
						OnChange: func(v string) {
							app.Bots.SetPrimaryBot(v)
						},
						OptionsFunc: func() []ui.Option[string] {
							opts := []ui.Option[string]{
								{Value: "", Label: locales.BotsSettingsPrimaryNone(cx)},
							}
							for _, b := range app.Bots.SortedBots() {
								opts = append(opts, ui.Option[string]{
									Value: b.ID,
									Label: b.Name + " (@" + b.Handle + ")",
								})
							}
							return opts
						},
					},
				}),
				settingItem(cx, app, "bots.permission", motion.FormRow{
					TitleFunc: func() string { return locales.BotsSettingsDefaultPerm(cx) },
					Control: motion.Select[string]{
						TestID: "settings-bots-permission-select",
						Value:  func() string { return string(app.DaemonConfig.Get().Bots.EffectivePermissionMode()) },
						OnChange: func(v string) {
							app.Bots.SaveBotsConfig(func(c *protocol.BotsConfig) {
								c.DefaultPermissionMode = protocol.BotPermissionMode(v)
							})
						},
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
								{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
								{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
								{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
							}
						},
					},
				}),
				settingItem(cx, app, "bots.look-around", motion.FormRow{
					TitleFunc: func() string { return locales.BotsSettingsLookAround(cx) },
					Control: motion.Select[string]{
						TestID: "settings-bots-lookaround-select",
						Value: func() string {
							hrs := app.DaemonConfig.Get().Bots.EffectiveLookAroundHours()
							if hrs == 0 {
								return "-1"
							}
							return strconv.Itoa(hrs)
						},
						OnChange: func(v string) {
							hrs, _ := strconv.Atoi(v)
							app.Bots.SaveBotsConfig(func(c *protocol.BotsConfig) {
								c.DefaultLookAroundHours = hrs
							})
						},
						OptionsFunc: func() []ui.Option[string] {
							return lookAroundOptions(cx, "-1", app.DaemonConfig.Get().Bots.EffectiveLookAroundHours())
						},
					},
				}),
				settingItem(cx, app, "bots.memory-upkeep", motion.FormRow{
					TitleFunc: func() string { return locales.BotsSettingsMemoryUpkeep(cx) },
					Control: motion.Select[string]{
						TestID: "settings-bots-upkeep-select",
						Value:  func() string { return string(app.DaemonConfig.Get().Bots.EffectiveMemoryUpkeep()) },
						OnChange: func(v string) {
							app.Bots.SaveBotsConfig(func(c *protocol.BotsConfig) {
								c.DefaultMemoryUpkeep = protocol.BotMemoryUpkeepFrequency(v)
							})
						},
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: string(protocol.BotMemoryUpkeepDaily), Label: locales.BotsUpkeepDaily(cx)},
								{Value: string(protocol.BotMemoryUpkeepWeekly), Label: locales.BotsUpkeepWeekly(cx)},
								{Value: string(protocol.BotMemoryUpkeepOff), Label: locales.BotsUpkeepOff(cx)},
							}
						},
					},
				}),
			},
		},
	)
}

// lookAroundOptions are the hours between two looks, with off as the value that ends them. current is offered too, as a bot made elsewhere may have any number of hours.
func lookAroundOptions(cx *core.Scope, off string, current int) []ui.Option[string] {
	out := []ui.Option[string]{{Value: off, Label: locales.BotsUpkeepOff(cx)}}
	return append(out, numberOptions([]int{2, 4, 8, 12}, current, "h")...)
}

// numberOptions are choices and, when it is positive, current, each followed by unit.
func numberOptions(choices []int, current int, unit string) []ui.Option[string] {
	var out []ui.Option[string]
	for _, o := range limitOptions(choices, max(current, 0), strconv.Itoa) {
		if o.Value > 0 {
			out = append(out, ui.Option[string]{Value: o.Label, Label: o.Label + unit})
		}
	}
	return out
}
