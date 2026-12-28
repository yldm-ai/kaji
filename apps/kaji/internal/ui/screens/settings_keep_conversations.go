package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// keptConversationsSection is the switch of a phone or tablet that keeps the last conversations for the time a computer is out of reach. Turning it off deletes them.
func keptConversationsSection(cx *core.Scope, app *state.AppState) core.Node {
	if !app.PhoneCopy.Supported() {
		return core.Group{}
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.SettingsPrivacy(cx) },
		Children: []core.Node{
			settingItem(cx, app, "general.keep-conversations", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsKeepConversations(cx) },
				DetailFunc: func() string { return locales.SettingsKeepConversationsDetail(cx) },
				Control: motion.Switch{
					TestID:  "settings-keep-conversations",
					Checked: app.PhoneCopy.On,
					OnChange: func(on bool) {
						if err := app.PhoneCopy.SetOn(on); err != nil {
							app.NotifyError(err.Error())
						}
					},
				},
			}),
		},
	}
}
