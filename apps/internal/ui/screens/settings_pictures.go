package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// picturesSection sets the service that makes pictures for the sessions of the active host. off means that its sessions get no such tool anyway.
func picturesSection(cx *core.Scope, app *state.AppState, off func() bool) core.Node {
	service := func() protocol.PictureService { return app.DaemonConfig.Get().Pictures }
	field := func(cx *core.Scope, id string, of func(*protocol.PictureService) *string, label func(*core.Scope) string, placeholder string) core.Node {
		text := newHostField(cx, app, func() string {
			p := service()
			return *of(&p)
		})
		save := func() {
			if v, changed := text.Edit(); changed {
				app.UpdateDaemonConfig(func(c *protocol.DaemonConfig) {
					server := c.Pictures.Server()
					*of(&c.Pictures) = v
					// A key that the host has not confirmed yet is for the server it was entered for: another one must not get it, and the host refuses one without a server.
					if c.Pictures.Server() != server {
						c.Pictures.Key = ""
					}
				}, func(protocol.DaemonConfig) { text.Saved(v) })
			}
		}
		return motion.Input{
			TestID:          id,
			Value:           text.Get,
			OnChange:        text.Set,
			OnBlur:          save,
			OnSubmit:        func(string) { save() },
			Disabled:        off,
			NoAutoCorrect:   true,
			PlaceholderFunc: func() string { return placeholder },
			LabelFunc:       func() string { return label(cx) },
			StyleFunc:       fieldWidth(cx, 260),
		}
	}
	key := core.NewSignal(cx, "")
	onHostChange(cx, app, func() { key.Set("") })
	saveKey := func() {
		typed := key.GetUntracked()
		if strings.TrimSpace(typed) == "" {
			return
		}
		app.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { c.Pictures.Key = typed }, func(protocol.DaemonConfig) {
			if key.GetUntracked() == typed {
				key.Set("")
			}
		})
	}
	return core.Show{
		When: func() bool { return app.ServerInfo.Get().Features.PictureService },
		Then: func(cx *core.Scope) core.Node {
			return motion.FormSection{
				TitleFunc: sectionTitle(cx, locales.SettingsPictures),
				Children: []core.Node{
					settingItem(cx, app, "session-tools.pictures", motion.FormRow{
						TitleFunc:  func() string { return locales.SettingsPicturesService(cx) },
						DetailFunc: func() string { return locales.SettingsPicturesServiceDetail(cx) },
						Disabled:   off,
						Control:    field(cx, "settings-pictures-url", func(p *protocol.PictureService) *string { return &p.URL }, locales.SettingsPicturesService, "https://api.openai.com/v1"),
					}),
					core.Show{
						When: func() bool { return service().URL != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								settingItem(cx, app, "session-tools.pictures-model", motion.FormRow{
									TitleFunc: func() string { return locales.SettingsPicturesModel(cx) },
									Disabled:  off,
									Control:   field(cx, "settings-pictures-model", func(p *protocol.PictureService) *string { return &p.Model }, locales.SettingsPicturesModel, "gpt-image-2"),
								}),
								settingItem(cx, app, "session-tools.pictures-key", motion.FormRow{
									TitleFunc: func() string { return locales.SettingsPicturesKey(cx) },
									Disabled:  off,
									Control: motion.Input{
										TestID:        "settings-pictures-key",
										Value:         key.Get,
										OnChange:      key.Set,
										OnBlur:        saveKey,
										OnSubmit:      func(string) { saveKey() },
										Disabled:      off,
										Masked:        true,
										NoAutoCorrect: true,
										PlaceholderFunc: func() string {
											if service().KeySet {
												return locales.SettingsPicturesKeyKept(cx)
											}
											return ""
										},
										LabelFunc: func() string { return locales.SettingsPicturesKey(cx) },
										StyleFunc: fieldWidth(cx, 260),
									},
								}),
							}
						},
					},
				},
			}
		},
	}
}
