package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsTerminalProfiles edits the programs that a new terminal of the active host can start, as a text with one on each line.
func settingsTerminalProfiles(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	text := newHostField(cx, app, func() string { return state.TerminalProfileLines(app.TerminalProfiles()) })
	wrong := core.NewMemo(cx, func() string {
		v, _ := text.Edit()
		if _, err := state.ParseTerminalProfiles(v, app.TerminalProfiles()); err != nil {
			return err.Error()
		}
		return ""
	})
	return hostSettings(cx, app, motion.FormSection{
		TestID:     "settings-terminal-profiles",
		TitleFunc:  func() string { return locales.TerminalProfiles(cx) },
		FooterFunc: func() string { return locales.TerminalProfilesHint(cx) },
		Children: []core.Node{
			settingItem(cx, app, "terminal.profiles", core.View{
				Style: core.Style{Gap: 8, Padding: core.Symmetric(10, 12)},
				Children: []core.Node{
					motion.Input{
						TestID:        "settings-terminal-profiles-input",
						Value:         text.Get,
						OnChange:      text.Set,
						Multiline:     true,
						NoAutoCorrect: true,
						Placeholder:   "Fish: fish -l\nPython: python3 -i",
						LabelFunc:     func() string { return locales.TerminalProfiles(cx) },
						StyleFunc:     func() core.Style { return core.Style{MinHeight: core.Pt(96)} },
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
						Children: []core.Node{
							core.View{Style: core.Style{FlexShrink: core.Shrink(1)}, Children: []core.Node{core.Show{
								When: func() bool { return wrong.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.TerminalProfilesWrong(cx, wrong.Get()) }, 12, ui.Regular, colors.Danger)
								},
							}}},
							motion.Action{
								TestID:   "settings-terminal-profiles-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { _, changed := text.Edit(); return !changed || wrong.Get() != "" },
								OnPress: func() {
									v, _ := text.Edit()
									app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
										if next, err := state.ParseTerminalProfiles(v, cfg.TerminalProfiles); err == nil {
											cfg.TerminalProfiles = next
										}
									}, func(protocol.DaemonConfig) { text.Saved(v) })
								},
							},
						},
					},
				},
			}),
		},
	})
}
