package screens

import (
	"context"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsProfilesAndSkills renders the Session Profiles list with a create/edit form over every profile field, and the discovered SKILL.md browser.
func settingsProfilesAndSkills(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	editingID := core.NewSignal(cx, "")
	nameIn := core.NewSignal(cx, "")
	descIn := core.NewSignal(cx, "")
	provIn := core.NewSignal(cx, "demo")
	modelIn := core.NewSignal(cx, "")
	modeIn := core.NewSignal(cx, "default")
	thinkIn := core.NewSignal(cx, "")
	sysPromptIn := core.NewSignal(cx, "")
	// Sessions do not get a profile's skills yet, so the form does not offer them and keeps those a profile already names.
	skillsIn := core.NewSignalFunc(cx, []string(nil), nil)
	mcpIn := core.NewSignal(cx, "")
	optionsIn := core.NewSignalFunc(cx, map[string]any(nil), nil)
	formErr := core.NewSignal(cx, "")
	saving := core.NewSignal(cx, false)
	// shown counts what the form was filled with, so that the answer to a save does not empty what it was filled with since.
	shown := 0

	resetForm := func() {
		shown++
		editingID.Set("")
		nameIn.Set("")
		descIn.Set("")
		provIn.Set("demo")
		modelIn.Set("")
		modeIn.Set("default")
		thinkIn.Set("")
		sysPromptIn.Set("")
		skillsIn.Set(nil)
		mcpIn.Set("")
		optionsIn.Set(nil)
		formErr.Set("")
	}
	onHostChange(cx, app, resetForm)
	editProfile := func(p protocol.SessionProfile) {
		shown++
		editingID.Set(p.ID)
		nameIn.Set(p.Name)
		descIn.Set(p.Description)
		provIn.Set(p.Provider)
		modelIn.Set(p.Model)
		modeIn.Set(p.Mode)
		thinkIn.Set(p.ThinkingOption)
		sysPromptIn.Set(p.SystemPrompt)
		skillsIn.Set(append([]string(nil), p.Skills...))
		mcpIn.Set("")
		if len(p.McpServers) > 0 {
			if b, err := jsonv2.Marshal(p.McpServers, jsonv1.DefaultOptionsV1(), jsontext.WithIndent("  ")); err == nil {
				mcpIn.Set(string(b))
			}
		}
		optionsIn.Set(p.ProviderOptions)
		formErr.Set("")
	}
	formProvider := func() *protocol.ProviderSnapshotEntry { return app.ProviderByID(provIn.Get()) }
	formModel := func() *protocol.AgentModelDefinition {
		p := formProvider()
		if p == nil {
			return nil
		}
		for _, m := range p.Models {
			if m.ID == modelIn.Get() {
				m := m
				return &m
			}
		}
		return nil
	}

	saveProfile := func() {
		if saving.GetUntracked() {
			return
		}
		n := strings.TrimSpace(nameIn.GetUntracked())
		if n == "" {
			formErr.Set(locales.ProfilesNameRequired(cx))
			return
		}
		var mcp map[string]protocol.McpServerConfig
		if raw := strings.TrimSpace(mcpIn.GetUntracked()); raw != "" {
			if err := jsonv2.Unmarshal([]byte(raw), &mcp, jsonv1.DefaultOptionsV1()); err != nil {
				formErr.Set(locales.ProfilesMcpInvalid(cx) + ": " + err.Error())
				return
			}
		}
		p := protocol.SessionProfile{
			ID:              editingID.GetUntracked(),
			Name:            n,
			Description:     strings.TrimSpace(descIn.GetUntracked()),
			Provider:        provIn.GetUntracked(),
			Model:           modelIn.GetUntracked(),
			Mode:            modeIn.GetUntracked(),
			ThinkingOption:  thinkIn.GetUntracked(),
			SystemPrompt:    strings.TrimSpace(sysPromptIn.GetUntracked()),
			Skills:          skillsIn.GetUntracked(),
			McpServers:      mcp,
			ProviderOptions: optionsIn.GetUntracked(),
		}
		saving.Set(true)
		saved := shown
		app.SaveSessionProfile(p, func(err error) {
			saving.Set(false)
			switch {
			case err != nil && shown == saved:
				formErr.Set(app.UserError(err))
				return
			case err != nil:
				app.NotifyError(n + ": " + app.FailureReason(err))
				return
			case shown == saved:
				resetForm()
			}
			app.NotifyInfo(n)
		})
	}

	field := func(title func() string, control core.Node) core.Node {
		return motion.FormRow{
			TitleFunc: title,
			Control: core.View{
				StyleFunc: fieldWidth(cx, 260),
				Children:  []core.Node{control},
			},
		}
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.ProfilesTitle(cx) },
			Children: []core.Node{
				core.Each(func() []protocol.SessionProfile { return app.Profiles.Get() }, func(p protocol.SessionProfile) string { return p.ID },
					func(cx *core.Scope, item func() protocol.SessionProfile, _ func() int) core.Node {
						return motion.FormRow{
							TitleFunc: func() string { return item().Name },
							DetailFunc: func() string {
								p := item()
								parts := []string{p.Provider}
								for _, v := range []string{p.Model, p.Mode, p.ThinkingOption, p.Description} {
									if v != "" {
										parts = append(parts, v)
									}
								}
								return strings.Join(parts, " · ")
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TextFunc: func() string { return locales.ProfilesApply(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.ApplyProfile(item()) },
									},
									motion.IconButton{
										TestID:    "profile-edit-" + item().ID,
										Icon:      lucide.Pencil,
										Size:      26,
										LabelFunc: func() string { return locales.ProfilesEdit(cx) },
										OnPress:   func() { editProfile(item()) },
									},
									core.Show{
										When: func() bool { return !item().Builtin },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{
												Icon:      lucide.Trash,
												Size:      26,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress: func() {
													cl := app.AskedClient()
													if cl == nil {
														return
													}
													id := item().ID
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
														defer cancel()
														err := cl.DeleteProfile(ctx, id)
														app.Scope.Post(func() {
															if err != nil {
																app.NotifyError(err.Error())
															} else if editingID.GetUntracked() == id {
																// Saving it would bring the profile back.
																resetForm()
															}
														})
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
									},
								},
							},
						}
					}),
			},
		},
		motion.FormSection{
			TestID: "profile-editor",
			TitleFunc: func() string {
				if editingID.Get() != "" {
					return locales.ProfilesEditTitle(cx)
				}
				return locales.ProfilesNewTitle(cx)
			},
			Children: []core.Node{
				field(func() string { return locales.ProjectsName(cx) }, motion.Input{
					TestID: "profile-name-input",
					Value:  nameIn.Get,
					OnChange: func(v string) {
						nameIn.Set(v)
						formErr.Set("")
					},
					PlaceholderFunc: func() string { return locales.ProfilesNamePlaceholder(cx) },
					LabelFunc:       func() string { return locales.ProjectsName(cx) },
				}),
				field(func() string { return locales.ProfilesDescription(cx) }, motion.Input{
					TestID:    "profile-description-input",
					Value:     descIn.Get,
					OnChange:  descIn.Set,
					LabelFunc: func() string { return locales.ProfilesDescription(cx) },
				}),
				field(func() string { return locales.SettingsProviders(cx) }, motion.Select[string]{
					TestID: "profile-provider-select",
					Style:  core.Style{Width: core.Pt(260)},
					Value:  provIn.Get,
					OnChange: func(id string) {
						provIn.Set(id)
						modelIn.Set("")
						thinkIn.Set("")
						optionsIn.Set(nil)
						// An agent without a default gets no mode, because the one of the agent before means nothing to it.
						mode := ""
						if p := app.ProviderByID(id); p != nil {
							mode = p.DefaultModeID
						}
						modeIn.Set(mode)
					},
					OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, p := range app.Providers.Get() {
							if !p.Enabled {
								continue
							}
							label := p.Label
							if label == "" {
								label = p.Provider
							}
							out = append(out, ui.Option[string]{Value: p.Provider, Label: label, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
						}
						return out
					},
					LabelFunc: func() string { return locales.SettingsProviders(cx) },
				}),
				field(func() string { return locales.ProfilesModel(cx) }, motion.Select[string]{
					TestID:      "profile-model-select",
					Style:       core.Style{Width: core.Pt(260)},
					Value:       modelIn.Get,
					Placeholder: locales.ComposerModelDefault(cx),
					OnClear:     func() { modelIn.Set(""); thinkIn.Set("") },
					OnChange: func(id string) {
						modelIn.Set(id)
						thinkIn.Set("")
					},
					Searchable: true,
					OptionsFunc: func() []ui.Option[string] {
						p := formProvider()
						if p == nil {
							return nil
						}
						out := make([]ui.Option[string], 0, len(p.Models))
						for _, m := range p.Models {
							out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
						}
						return out
					},
					LabelFunc: func() string { return locales.ProfilesModel(cx) },
				}),
				core.Show{
					When: func() bool { p := formProvider(); return p != nil && len(p.Modes) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return field(func() string { return locales.ProfilesMode(cx) }, motion.Select[string]{
							TestID:   "profile-mode-select",
							Style:    core.Style{Width: core.Pt(260)},
							Value:    modeIn.Get,
							OnChange: modeIn.Set,
							OptionsFunc: func() []ui.Option[string] {
								p := formProvider()
								if p == nil {
									return nil
								}
								out := make([]ui.Option[string], 0, len(p.Modes))
								for _, m := range p.Modes {
									out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
								}
								return out
							},
							LabelFunc: func() string { return locales.ProfilesMode(cx) },
						})
					},
				},
				core.Show{
					When: func() bool { m := formModel(); return m != nil && len(m.ThinkingOptions) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return field(func() string { return locales.ProfilesThinking(cx) }, motion.Select[string]{
							TestID:      "profile-thinking-select",
							Style:       core.Style{Width: core.Pt(260)},
							Value:       thinkIn.Get,
							Placeholder: locales.ComposerModelDefault(cx),
							OnClear:     func() { thinkIn.Set("") },
							OnChange:    thinkIn.Set,
							OptionsFunc: func() []ui.Option[string] {
								m := formModel()
								if m == nil {
									return nil
								}
								out := make([]ui.Option[string], 0, len(m.ThinkingOptions))
								for _, o := range m.ThinkingOptions {
									out = append(out, ui.Option[string]{Value: o.ID, Label: o.Label})
								}
								return out
							},
							LabelFunc: func() string { return locales.ProfilesThinking(cx) },
						})
					},
				},
				core.Each(func() []protocol.AgentOptionControl {
					p := formProvider()
					if p == nil {
						return nil
					}
					return state.ControlsForModel(*p, modelIn.Get())
				}, func(c protocol.AgentOptionControl) string { return c.Type + ":" + c.Key },
					func(cx *core.Scope, item func() protocol.AgentOptionControl, _ func() int) core.Node {
						c := item()
						setOption := func(v any) {
							next := make(map[string]any)
							for k, val := range optionsIn.GetUntracked() {
								next[k] = val
							}
							if v == nil {
								delete(next, c.Key)
							} else {
								next[c.Key] = v
							}
							if len(next) == 0 {
								next = nil
							}
							optionsIn.Set(next)
						}
						if c.Type == "select" {
							return field(func() string { return item().Label }, motion.Select[string]{
								TestID: "profile-option-" + c.Key,
								Style:  core.Style{Width: core.Pt(260)},
								// Another model may offer other choices under the same key.
								OptionsFunc: func() []ui.Option[string] {
									choices := item().Choices
									out := make([]ui.Option[string], 0, len(choices))
									for _, ch := range choices {
										out = append(out, ui.Option[string]{Value: ch.Value, Label: ch.Label})
									}
									return out
								},
								Value: func() string {
									if v, ok := optionsIn.Get()[c.Key].(string); ok {
										return v
									}
									d, _ := item().DefaultValue.(string)
									return d
								},
								OnChange: func(v string) { setOption(v) },
								Label:    c.Label,
							})
						}
						return motion.FormRow{
							TitleFunc:  func() string { return item().Label },
							DetailFunc: func() string { return item().Description },
							Control: motion.Switch{
								TestID:   "profile-option-" + c.Key,
								Label:    c.Label,
								Checked:  func() bool { v, _ := optionsIn.Get()[c.Key].(bool); return v },
								OnChange: func(on bool) { setOption(on) },
							},
						}
					}),
				field(func() string { return locales.SchedulesPrompt(cx) }, motion.Input{
					TestID:          "profile-prompt-input",
					Multiline:       true,
					Value:           sysPromptIn.Get,
					OnChange:        sysPromptIn.Set,
					PlaceholderFunc: func() string { return locales.ProfilesPromptPlaceholder(cx) },
					LabelFunc:       func() string { return locales.SchedulesPrompt(cx) },
				}),
				field(func() string { return locales.ProfilesMcpServers(cx) }, motion.Input{
					NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
					TestID:      "profile-mcp-input",
					Multiline:   true,
					Value:       mcpIn.Get,
					OnChange:    mcpIn.Set,
					Placeholder: `{"docs": {"type": "http", "url": "https://example.com/mcp"}}`,
					LabelFunc:   func() string { return locales.ProfilesMcpServers(cx) },
				}),
				core.Show{
					When: func() bool { return formErr.Get() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID:   "profile-form-error",
							Style:    core.Style{Padding: core.Symmetric(0, 14)},
							Children: []core.Node{theme.Textf(formErr.Get, 12, ui.Regular, colors.Danger)},
						}
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6, Padding: core.All(12)},
					Children: []core.Node{
						motion.Reveal{
							When: func() bool { return editingID.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "profile-cancel-edit", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: resetForm}
							},
						},
						motion.Action{TestID: "profile-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Busy: saving.Get, OnPress: saveProfile},
					},
				},
			},
		},
		settingsBundledSkills(cx, app),
		core.Show{
			When: func() bool { return app.ServerInfo.Get().Features.RepositorySkills },
			Then: func(cx *core.Scope) core.Node { return settingsRepositorySkills(cx, app) },
		},
		settingsTaskRules(cx, app),
		settingsDiscoveredSkills(cx, app),
	}
}
