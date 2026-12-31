package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// addressesRow takes the addresses under which other devices reach the active host and that it cannot find itself.
func addressesRow(cx *core.Scope, app *state.AppState) core.Node {
	text := newHostField(cx, app, func() string { return shellkit.SharedPathsText(app.DaemonConfig.Get().Addresses) })
	save := func() {
		if v, changed := text.Edit(); changed {
			app.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { c.Addresses = shellkit.ParseSharedPaths(v) }, func(protocol.DaemonConfig) { text.Saved(v) })
		}
	}
	return motion.FormRow{
		TitleFunc: func() string { return locales.SettingsAddresses(cx) },
		Control: motion.Input{
			NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
			TestID:      "settings-addresses",
			Value:       text.Get,
			OnChange:    text.Set,
			OnBlur:      save,
			OnSubmit:    func(string) { save() },
			Placeholder: "mac.example.com, https://kaji.example.com",
			LabelFunc:   func() string { return locales.SettingsAddresses(cx) },
			StyleFunc:   fieldWidth(cx, 260),
		},
	}
}
