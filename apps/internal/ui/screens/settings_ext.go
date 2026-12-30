package screens

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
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
	"github.com/yldm-ai/kaji/apps/internal/ui/providerauth"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

func settingsIntegrations(cx *core.Scope, app *state.AppState) core.Node {
	accounts := settingsConnectedAccounts(cx, app)
	tasks := motion.FormSection{
		TitleFunc: func() string { return locales.IntegrationsTaskTitle(cx) },
		Children: []core.Node{
			settingItem(cx, app, "integrations.github-issues", settingsGitHubAccounts(cx, app)),
			settingItem(cx, app, "integrations.linear", motion.FormRow{
				Title:      "Linear",
				DetailFunc: func() string { return locales.IntegrationsLinearDetail(cx) },
				Control:    motion.Action{TestID: "settings-linear-refresh", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, LabelFunc: func() string { return locales.IntegrationsLinearRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.RefreshLinearIssues},
			}),
			settingItem(cx, app, "integrations.jira", motion.FormRow{
				Title:      "Jira",
				DetailFunc: func() string { return locales.IntegrationsJiraDetail(cx) },
				Control:    motion.Action{TestID: "settings-jira-refresh", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, LabelFunc: func() string { return locales.IntegrationsJiraRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.RefreshJiraIssues},
			}),
		},
	}
	if app.Cloudflare == nil {
		return core.Group{accounts, tasks}
	}
	return core.Group{accounts, tasks, settingsCloudflare(cx, app)}
}

func settingsConnectedAccounts(cx *core.Scope, app *state.AppState) core.Node {
	if app.ProviderAuth == nil {
		return nil
	}
	cx.Effect(func() {
		if app.Connected() {
			app.ActiveHostID.Get()
			cx.Untrack(app.ProviderAuth.Refresh)
		}
	})
	openProvider := app.ProviderAuth.OpenProvider
	selectProvider := func(id string) {
		if id == protocol.ProviderAuthCloudflare && app.Cloudflare != nil {
			app.Cloudflare.Show()
			return
		}
		openProvider.Set(id)
	}
	return core.Group{
		settingItem(cx, app, "integrations.connected-accounts", providerauth.AccountsListView(cx, providerauth.AccountsListProps{
			Providers: app.ProviderAuth.Providers.Get,
			OnSelect:  selectProvider,
			TestID:    "settings-connected-accounts",
		})),
		core.Show{
			When: func() bool { return openProvider.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				id := core.Untracked(cx, openProvider.Get)
				closeModal := func() { openProvider.Set("") }
				var openConsole func()
				if id == protocol.ProviderAuthCloudflare && app.Cloudflare != nil {
					openConsole = func() {
						closeModal()
						app.Cloudflare.Show()
					}
				}
				return core.Modal{
					TestID:         "provider-auth-modal-" + id,
					Presentation:   core.ModalFullScreen,
					Label:          providerauth.ProviderDisplayName(id),
					OnRequestClose: func(string) { closeModal() },
					Children: []core.Node{
						providerauth.ConnectView(cx, providerauth.ConnectProps{
							Provider:      id,
							Status:        func() protocol.ProviderAuthStatus { return app.ProviderAuth.StatusOf(id) },
							Busy:          func() bool { return app.ProviderAuth.BusyProvider.Get() == id },
							Pending:       func() bool { return app.ProviderAuth.PendingProvider.Get() == id },
							Error:         func() string { return app.ProviderAuth.ErrorOf(id) },
							Offline:       func() bool { return !app.Connected() },
							ShowHeader:    true,
							OnBack:        closeModal,
							OnConnect:     func(clientID string) { app.ProviderAuth.StartOAuth(id, clientID, nil) },
							OnCancel:      func() { app.ProviderAuth.CancelOAuth(id) },
							OnSaveToken:   func(token string) { app.ProviderAuth.SaveToken(id, token, nil) },
							OnDisconnect:  func() { app.ProviderAuth.Disconnect(id, nil) },
							OnOpenConsole: openConsole,
							TestID:        "provider-auth-" + id,
						}),
					},
				}
			},
		},
	}
}

// settingsGitHubAccounts is the row of GitHub Issues with the GitHub hosts the active host's gh is signed in to, and the command that signs in to the others.
func settingsGitHubAccounts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	accounts := core.NewSignal[*protocol.ForgeAccounts](cx, nil)
	failure := core.NewSignal(cx, "")
	load := func() {
		app.LoadGitHubAccounts(func(a protocol.ForgeAccounts, err error) {
			failure.Set("")
			if err != nil {
				failure.Set(err.Error())
				return
			}
			accounts.Set(&a)
		})
	}
	cx.Effect(func() {
		if app.Connected() {
			app.ActiveHostID.Get()
			cx.Untrack(load)
		}
	})
	onHostChange(cx, app, func() {
		accounts.Set(nil)
		failure.Set("")
	})
	def := protocol.LookupForgeDefinition("github")
	line := func(text func() string, color func() core.Color) core.Node {
		return theme.Textf(text, 12.5, ui.Regular, color)
	}
	below := core.View{Style: core.Style{Gap: 4, Margin: core.Edges{Top: 4}}, Children: []core.Node{
		core.Show{When: func() bool { return failure.Get() != "" }, Then: func(cx *core.Scope) core.Node { return line(failure.Get, colors.Danger) }},
		core.Show{When: func() bool { a := accounts.Get(); return a != nil && !a.CLIInstalled }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "settings-github-missing", Children: []core.Node{line(func() string { return locales.ForgeCliNotInstalled(cx, def.CLI) }, colors.Text)}}
		}},
		core.Each(func() []protocol.ForgeAccount {
			if a := accounts.Get(); a != nil {
				return a.Accounts
			}
			return nil
		}, func(a protocol.ForgeAccount) string { return a.Host }, func(cx *core.Scope, item func() protocol.ForgeAccount, _ func() int) core.Node {
			signedOut := func() bool { in := item().SignedIn; return in != nil && !*in }
			command := func() string { return def.SignInCommandFor(item().Host) }
			return core.View{TestID: "settings-github-" + item().Host, Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				line(func() string { return item().Host }, colors.Text),
				line(func() string {
					switch in := item().SignedIn; {
					case in == nil:
						return locales.ForgeAccountUnknown(cx)
					case *in:
						return locales.ForgeAccountSignedIn(cx)
					}
					return locales.ForgeAccountSignedOut(cx)
				}, colors.Muted),
				core.Show{When: signedOut, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
						core.Text{ContentFunc: command, Style: core.Style{FontFamily: ui.Mono, FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
						motion.IconButton{TestID: "settings-github-copy-" + item().Host, Icon: lucide.Copy, Size: 24, LabelFunc: func() string { return locales.ActionCopy(cx) }, OnPress: func() { cx.SetClipboard(core.Untracked(cx, command)) }},
					}}
				}},
			}}
		}),
	}}
	return motion.FormRow{
		Title:      "GitHub Issues",
		DetailFunc: func() string { return locales.IntegrationsGithubDetail(cx) },
		Below:      below,
		Control:    motion.Action{TestID: "settings-github-refresh", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: load},
	}
}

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
				formErr.Set(err.Error())
				return
			case err != nil:
				app.NotifyError(n + ": " + err.Error())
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
													cl := app.Client()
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
						if p := app.ProviderByID(id); p != nil && p.DefaultModeID != "" {
							modeIn.Set(p.DefaultModeID)
						}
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

// settingsVoiceAndSpeech configures dictation on this device and speech services on the daemon.
func settingsVoiceAndSpeech(cx *core.Scope, app *state.AppState) core.Node {
	engines := []ui.Option[string]{
		{Value: state.DictationSystem, LabelFunc: func() string { return locales.VoiceSystem(cx) }},
		{Value: state.DictationServer, LabelFunc: func() string { return locales.VoiceServer(cx) }},
	}
	if state.LocalVoiceSupported {
		engines = append(engines, ui.Option[string]{TestID: "dictation-x-asr", Value: state.DictationLocal, LabelFunc: func() string { return locales.VoiceLocal(cx) }})
	}
	speech := func() protocol.SpeechConfig { return app.DaemonConfig.Get().Speech }
	sttEndpoint := newHostField(cx, app, func() string { return speech().STTEndpoint })
	ttsEndpoint := newHostField(cx, app, func() string { return speech().TTSEndpoint })
	voiceName := newHostField(cx, app, func() string { return speech().Voice })
	language := newHostField(cx, app, func() string { return speech().Language })
	assistantProvider := newHostField(cx, app, func() string {
		if vm := speech().VoiceMode; vm != nil && vm.LLM != nil {
			return vm.LLM.Provider
		}
		return ""
	})
	fields := []struct {
		hostField
		put func(*protocol.SpeechConfig, string)
	}{
		{sttEndpoint, func(c *protocol.SpeechConfig, v string) { c.STTEndpoint = v }},
		{ttsEndpoint, func(c *protocol.SpeechConfig, v string) { c.TTSEndpoint = v }},
		{voiceName, func(c *protocol.SpeechConfig, v string) { c.Voice = v }},
		{language, func(c *protocol.SpeechConfig, v string) { c.Language = v }},
		{assistantProvider, func(c *protocol.SpeechConfig, v string) {
			vm := protocol.SpeechFeatureConfig{}
			if c.VoiceMode != nil {
				vm = *c.VoiceMode
			}
			llm := protocol.VoiceLLMConfig{}
			if vm.LLM != nil {
				llm = *vm.LLM
			}
			llm.Provider = v
			vm.LLM = &llm
			c.VoiceMode = &vm
		}},
	}
	app.RefreshLocalSpeechModels()
	hasKey := func() bool { return app.ServerInfo.Get().Features.SpeechKey }
	key := newHostField(cx, app, func() string { return "" })
	// voices are those of the service that speaks, empty while it has not told any.
	voices := core.NewSignalFunc[[]protocol.SpeechVoice](cx, nil, nil)
	loadVoices := func() { app.LoadSpeechVoices(voices.Set) }
	onHostChange(cx, app, func() { voices.Set(nil) })
	cx.Effect(func() {
		if app.ActiveHostID.Get(); hasKey() && app.Connected() {
			cx.Untrack(loadVoices)
		}
	})
	// An address is longer than a field beside its title.
	address := core.Style{Width: core.Pct(100), Margin: core.Edges{Top: 6}}

	saveSpeechCfg := func() {
		edits := map[int]string{}
		for i, f := range fields {
			if text, changed := f.Edit(); changed {
				edits[i] = text
			}
		}
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			cfg.Speech.Enabled = true
			for i, text := range edits {
				fields[i].put(&cfg.Speech, text)
			}
		}, func(protocol.DaemonConfig) {
			for i, text := range edits {
				fields[i].Saved(text)
			}
			// The key belongs to the addresses, so it follows them.
			if text, changed := key.Edit(); changed {
				app.SetSpeechKey(text, func() {
					key.Saved(text)
					app.NotifyInfo(locales.VoiceSettingsSaved(cx))
					loadVoices()
				})
				return
			}
			if hasKey() {
				loadVoices()
			}
			app.NotifyInfo(locales.VoiceSettingsSaved(cx))
			app.RefreshTunnelsAndHub()
		})
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.VoiceTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "voice.mode", motion.FormRow{
					TitleFunc:  func() string { return locales.VoiceModeToggle(cx) },
					DetailFunc: func() string { return locales.VoiceSubtitle(cx) },
					Control: motion.Switch{
						TestID:   "settings-voice-mode-switch",
						Checked:  app.VoiceModeEnabled.Get,
						OnChange: app.VoiceModeEnabled.Set,
					},
				}),
				settingItem(cx, app, "voice.server-stt", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceRecognition(cx) },
					DetailFunc: func() string {
						if app.DictationEngine.Get() == state.DictationLocal {
							return locales.VoiceLocalDetail(cx)
						}
						return ""
					},
					Control: motion.Select[string]{
						TestID:   "settings-dictation-engine",
						Options:  engines,
						Value:    app.DictationEngine.Get,
						Disabled: app.VoiceRecording.Get,
						OnChange: func(engine string) {
							if err := app.DictationEngine.Set(engine); err != nil {
								app.NotifyError(err.Error())
							}
						},
					},
				}),
				settingItem(cx, app, "voice.assistant", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantToggle(cx) },
					Control: motion.Switch{
						TestID:   "settings-voice-session-switch",
						Checked:  app.Speech.UseSession.Get,
						OnChange: app.Speech.UseSession.Set,
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.VoiceSpeechToText(cx) },
					Value: func() string {
						if app.DictationEngine.Get() == state.DictationLocal {
							if status := app.Speech.LocalStatus.Get(); status != "" {
								return status
							}
							return "X-ASR · zh / en"
						}
						return speechSiteSummary(cx, app.SpeechStatus.Get())
					},
				},
				core.Show{When: func() bool { return app.SpeechStatus.Get().TTSProvider != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{
						TitleFunc: func() string { return locales.VoiceTextToSpeech(cx) },
						Value:     func() string { return speechEngineName(cx, app.SpeechStatus.Get().TTSProvider) },
					}
				}},
				motion.FormRow{
					TitleFunc: func() string { return locales.VoiceTestTTS(cx) },
					Control: core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.VoiceTestTTS(cx) },
								Icon:     lucide.Volume2,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SpeakText("Kaji voice engine is ready.") },
							},
							motion.Action{
								TextFunc: func() string { return locales.VoiceStopAudio(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  app.StopAudioPlayback,
							},
						},
					},
				},
			},
		},
		hostSettings(cx, app, motion.FormSection{
			TitleFunc: func() string { return locales.VoiceServiceTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "voice.stt-endpoint", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceSTTEndpoint(cx) },
					Below:     motion.Input{TestID: "settings-voice-stt-endpoint", Value: sttEndpoint.Get, OnChange: sttEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/transcriptions", LabelFunc: func() string { return locales.VoiceSTTEndpoint(cx) }, Style: address},
				}),
				settingItem(cx, app, "voice.tts-endpoint", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceTTSEndpoint(cx) },
					Below:     motion.Input{TestID: "settings-voice-tts-endpoint", Value: ttsEndpoint.Get, OnChange: ttsEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/speech", LabelFunc: func() string { return locales.VoiceTTSEndpoint(cx) }, Style: address},
				}),
				core.Show{
					When: hasKey,
					Then: func(cx *core.Scope) core.Node {
						return settingItem(cx, app, "voice.key", motion.FormRow{
							TitleFunc: func() string { return locales.KajiAgentServiceKey(cx) },
							Control: core.View{
								Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								StyleFunc: fieldWidth(cx, 290),
								Children: []core.Node{
									motion.Input{
										TestID:        "settings-voice-key",
										Value:         key.Get,
										OnChange:      key.Set,
										Masked:        true,
										NoAutoCorrect: true,
										PlaceholderFunc: func() string {
											if app.SpeechStatus.Get().KeySet {
												return locales.KajiAgentServiceKeyKept(cx)
											}
											return ""
										},
										LabelFunc: func() string { return locales.KajiAgentServiceKey(cx) },
										Style:     core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
									},
									core.Show{
										When: func() bool { return app.SpeechStatus.Get().KeySet },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{TestID: "settings-voice-key-remove", Icon: lucide.X, Size: 24, LabelFunc: func() string { return locales.ProviderRemove(cx) + " · " + locales.KajiAgentServiceKey(cx) }, OnPress: func() { app.SetSpeechKey("", loadVoices) }}
										},
									},
								},
							},
						})
					},
				},
				settingItem(cx, app, "voice.name", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsVoice(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children: []core.Node{core.Show{
							When: func() bool { return len(voices.Get()) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return motion.Select[string]{
									TestID:      "settings-voice-choice",
									LabelFunc:   func() string { return locales.SettingsVoice(cx) },
									Placeholder: "alloy",
									OptionsFunc: func() []ui.Option[string] { return voiceOptions(voices.Get(), voiceName.Get()) },
									Value:       voiceName.Get,
									OnChange:    voiceName.Set,
									OnClear:     func() { voiceName.Set("") },
									Searchable:  true,
									Style:       core.Style{Width: core.Pct(100)},
								}
							},
							Else: func(cx *core.Scope) core.Node {
								return motion.Input{TestID: "settings-voice-name", Value: voiceName.Get, OnChange: voiceName.Set, Placeholder: "alloy / nova / shimmer", Label: locales.SettingsVoice(cx)}
							},
						}},
					},
				}),
				settingItem(cx, app, "voice.language", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceLanguage(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{TestID: "settings-voice-language", Value: language.Get, OnChange: language.Set, Placeholder: "en / ja / zh", Label: locales.VoiceLanguage(cx)}},
					},
				}),
				settingItem(cx, app, "voice.assistant-provider", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantProvider(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{TestID: "settings-voice-session-provider", Value: assistantProvider.Get, OnChange: assistantProvider.Set, PlaceholderFunc: func() string { return app.DaemonConfig.Get().DefaultProvider }, Label: locales.VoiceAssistantProvider(cx)}},
					},
				}),
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{TestID: "settings-voice-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveSpeechCfg, Disabled: func() bool {
							if _, changed := key.Edit(); changed {
								return false
							}
							for _, f := range fields {
								if _, changed := f.Edit(); changed {
									return false
								}
							}
							return true
						}},
					},
				},
			},
		}),
		localSpeechModelsSection(cx, app),
	}
}

// voiceOptions are the voices to choose from. One that is set and that the service does not name stays in the list.
func voiceOptions(voices []protocol.SpeechVoice, set string) []ui.Option[string] {
	options := make([]ui.Option[string], 0, len(voices)+1)
	if set != "" && !slices.ContainsFunc(voices, func(v protocol.SpeechVoice) bool { return v.ID == set }) {
		options = append(options, ui.Option[string]{Value: set, Label: set})
	}
	for _, v := range voices {
		options = append(options, ui.Option[string]{TestID: "speech-voice-" + v.ID, Value: v.ID, Label: cmp.Or(v.Name, v.ID)})
	}
	return options
}

// speechEngineName is what people call the engine a daemon reports, or the engine's own name for one this app does not know.
func speechEngineName(cx *core.Scope, engine string) string {
	switch engine {
	case "openai":
		return "OpenAI"
	case "whisper-cli":
		return "whisper.cpp"
	case "macos-say":
		return "macOS"
	case "espeak":
		return "eSpeak"
	case "native":
		return locales.VoiceSystem(cx)
	}
	return engine
}

// speechSiteSummary describes the dictation STT engine: provider, model, and language.
func speechSiteSummary(cx *core.Scope, st protocol.SpeechStatus) string {
	if st.Dictation == nil {
		return speechEngineName(cx, st.STTProvider)
	}
	parts := []string{speechEngineName(cx, st.Dictation.STTProvider)}
	if st.Dictation.STTModel != "" && st.Dictation.STTModel != st.Dictation.STTProvider {
		parts = append(parts, st.Dictation.STTModel)
	}
	if st.Dictation.Language != "" {
		parts = append(parts, st.Dictation.Language)
	}
	return strings.Join(parts, " · ")
}

// localSpeechModelsSection lists downloadable whisper.cpp models for the whisper-cli provider with download progress and delete.
func localSpeechModelsSection(cx *core.Scope, app *state.AppState) core.Node {
	return motion.FormSection{
		TitleFunc: func() string { return locales.VoiceLocalModels(cx) },
		Children: []core.Node{
			core.Each(app.Speech.LocalModels.Get, func(m protocol.LocalSpeechModel) string { return m.ID },
				func(cx *core.Scope, item func() protocol.LocalSpeechModel, _ func() int) core.Node {
					return motion.FormRow{
						TestID:    "local-model-row-" + item().ID,
						TitleFunc: func() string { return item().Label },
						DetailFunc: func() string {
							m := item()
							size := locales.VoiceModelSize(cx, strconv.FormatInt(m.DownloadSizeBytes/1_000_000, 10))
							if m.Status == "failed" && m.Error != "" {
								return size + " · " + m.Error
							}
							return size
						},
						Control: core.View{
							Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
							Children: []core.Node{
								core.Show{
									When: func() bool { return item().Status == "installed" },
									Then: func(cx *core.Scope) core.Node {
										return core.Group{
											motion.State{TextFunc: func() string {
												if item().InUse {
													return locales.VoiceModelInUse(cx)
												}
												return locales.VoiceModelInstalled(cx)
											}},
											motion.Action{
												TestID:   "local-model-delete-" + item().ID,
												TextFunc: func() string { return locales.VoiceModelDelete(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.DeleteLocalSpeechModel(item().ID) },
											},
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Show{
											When: func() bool { return item().Status == "downloading" },
											Then: func(cx *core.Scope) core.Node {
												return motion.State{TextFunc: func() string {
													m := item()
													pct := 0
													if m.TotalBytes > 0 {
														pct = int(m.ReceivedBytes * 100 / m.TotalBytes)
													}
													return locales.VoiceModelDownloading(cx, strconv.Itoa(pct))
												}}
											},
											Else: func(cx *core.Scope) core.Node {
												return motion.Action{
													TestID: "local-model-download-" + item().ID,
													TextFunc: func() string {
														if item().Status == "failed" {
															return locales.VoiceModelRetry(cx)
														}
														return locales.VoiceModelDownload(cx)
													},
													Icon:    lucide.Download,
													Variant: ui.ButtonOutline,
													Size:    ui.SizeSmall,
													OnPress: func() { app.DownloadLocalSpeechModel(item().ID) },
												}
											},
										}
									},
								},
							},
						},
					}
				}),
		},
	}
}

// settingsTunnelsAndHub manages Cloudflare Tunnel, Tailscale Funnel, Hub Connected Hosts, Directory Sync, and Push Devices.
func settingsTunnelsAndHub(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	hostName := core.NewSignal(cx, "")
	hostURL := core.NewSignal(cx, "")
	syncSrc := core.NewSignal(cx, "")
	syncDst := core.NewSignal(cx, "")
	pushToken := core.NewSignal(cx, "")
	pushEndpoint := core.NewSignal(cx, "")

	addHubHost := func() {
		cl := app.Client()
		u := strings.TrimSpace(hostURL.GetUntracked())
		n := strings.TrimSpace(hostName.GetUntracked())
		if cl == nil || u == "" {
			return
		}
		if n == "" {
			n = u
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: n, URL: u}); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				hostName.Set("")
				hostURL.Set("")
				app.NotifyInfo(n)
			})
			app.RefreshTunnelsAndHub()
		}()
	}

	probeHubHosts := func() {
		cl, host := app.Client(), app.ActiveHostID.GetUntracked()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hosts, err := cl.ProbeHubHosts(ctx)
			app.Scope.Post(func() {
				if app.ActiveHostID.GetUntracked() != host {
					return
				}
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				app.HubHosts.Set(hosts)
			})
		}()
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.TunnelsTitle(cx) },
			Children: []core.Node{
				core.Each(app.Tunnels.Get, func(t protocol.TunnelStatus) string { return t.Provider },
					func(cx *core.Scope, item func() protocol.TunnelStatus, _ func() int) core.Node {
						plain := motion.Look.Use(cx) != nil
						row := motion.FormRow{
							TitleFunc: func() string { return item().Provider },
							DetailFunc: func() string {
								t := item()
								if t.Running && t.PublicURL != "" {
									return t.PublicURL
								}
								if t.Running {
									return t.LocalAddr
								}
								if !t.Installed {
									return locales.SettingsProviderUnavailable(cx)
								}
								if plain {
									return ""
								}
								return locales.TunnelsSubtitle(cx)
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return item().Running },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.TunnelsStop(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													prov := item().Provider
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
														defer cancel()
														if err := cl.StopTunnel(ctx, prov); err != nil {
															app.Scope.Post(func() { app.NotifyError(err.Error()) })
														}
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.TunnelsStart(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Disabled: func() bool { return !item().Installed },
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													prov := item().Provider
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
														defer cancel()
														st, err := cl.StartTunnel(ctx, prov, "")
														app.Scope.Post(func() {
															if err != nil {
																app.NotifyError(err.Error())
																return
															}
															app.NotifyInfo(st.PublicURL)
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
						// The built-in providers are settings of SettingsIndex; a plugin's provider has no row there.
						if e, ok := state.SettingByID("tunnels." + item().Provider); ok {
							return settingItem(cx, app, e.ID, row)
						}
						return row
					}),
			},
		},

		// Hub Connected Hosts CRUD + Probe
		motion.FormSection{
			TitleFunc: func() string { return locales.HubTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hub.add-host", motion.FormRow{
					TitleFunc: func() string { return locales.HubHostName(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children: []core.Node{motion.Input{
							TestID:      "hub-host-name-input",
							Value:       hostName.Get,
							OnChange:    hostName.Set,
							Placeholder: "Mac Studio",
							LabelFunc:   func() string { return locales.HubHostName(cx) },
						}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.HubHostURL(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children: []core.Node{motion.Input{
							TestID:      "hub-host-url-input",
							Value:       hostURL.Get,
							OnChange:    hostURL.Set,
							Placeholder: "http://100.64.0.2:6767",
							LabelFunc:   func() string { return locales.HubHostURL(cx) },
						}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TestID:   "hub-probe-btn",
							TextFunc: func() string { return locales.HubProbeAll(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress:  probeHubHosts,
						},
						motion.Action{
							TestID:   "hub-add-host-btn",
							TextFunc: func() string { return locales.HubAddHost(cx) },
							Icon:     lucide.Plus,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  addHubHost,
						},
					},
				},
				core.Show{
					When: func() bool { return len(app.HubHosts.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(12)},
							Children: []core.Node{theme.Textf(func() string { return locales.HubHostsEmpty(cx) }, 12, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.HubHosts.Get, func(h protocol.ConnectedHost) string { return h.ID },
							func(cx *core.Scope, item func() protocol.ConnectedHost, _ func() int) core.Node {
								return settingItem(cx, app, state.HostSettingID(state.SettingsTunnels, item().ID), core.View{
									TestID: "hub-host-row-" + item().Name,
									Children: []core.Node{
										motion.FormRow{
											TitleFunc: func() string { return item().Name },
											DetailFunc: func() string {
												h := item()
												if h.LatencyMs > 0 {
													return fmt.Sprintf("%s · %dms", anytls.Redact(h.URL), h.LatencyMs)
												}
												return anytls.Redact(h.URL)
											},
											Control: core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													motion.State{TextFunc: func() string { return item().Status }},
													motion.IconButton{
														Icon:      lucide.Trash,
														Size:      24,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															cl := app.Client()
															if cl == nil {
																return
															}
															id := item().ID
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
																defer cancel()
																if err := cl.RemoveHubHost(ctx, id); err != nil {
																	app.Scope.Post(func() { app.NotifyError(err.Error()) })
																}
																app.RefreshTunnelsAndHub()
															}()
														},
													},
												},
											},
										},
									},
								})
							})
					},
				},
			},
		},

		// Directory sync controls
		settingsAtComputer(cx, motion.FormSection{
			TitleFunc: func() string { return locales.DirSyncSection(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hub.directory-sync", motion.FormRow{
					TitleFunc: func() string { return locales.DirSyncSource(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: syncSrc.Get, OnChange: syncSrc.Set, Placeholder: "/path/to/source", LabelFunc: func() string { return locales.DirSyncSource(cx) }}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.DirSyncTarget(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: syncDst.Get, OnChange: syncDst.Set, Placeholder: "/path/to/target", LabelFunc: func() string { return locales.DirSyncTarget(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TextFunc: func() string { return locales.DirSyncRun(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress: func() {
								cl := app.Client()
								src := strings.TrimSpace(syncSrc.GetUntracked())
								dst := strings.TrimSpace(syncDst.GetUntracked())
								if cl == nil || src == "" || dst == "" {
									return
								}
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
									defer cancel()
									res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: src, TargetDir: dst})
									app.Scope.Post(func() {
										if err != nil {
											app.NotifyError(err.Error())
											return
										}
										app.NotifyInfo(locales.DirSyncDone(cx, strconv.Itoa(len(res.Copied)), strconv.Itoa(len(res.Updated))))
									})
								}()
							},
						},
					},
				},
			},
		}),

		// Push Notifications & Registered Devices list
		motion.FormSection{
			TitleFunc: func() string { return locales.PushTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "push.register-device", motion.FormRow{
					TitleFunc: func() string { return locales.PushTokenLabel(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: pushToken.Get, OnChange: pushToken.Set, Placeholder: "ExponentPushToken[...]", LabelFunc: func() string { return locales.PushTokenLabel(cx) }}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.PushWebhookURLLabel(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: pushEndpoint.Get, OnChange: pushEndpoint.Set, Placeholder: "https://hooks.example.com/notify", LabelFunc: func() string { return locales.PushWebhookURLLabel(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TextFunc: func() string { return locales.ActionSave(cx) },
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress: func() {
								tok := strings.TrimSpace(pushToken.GetUntracked())
								if app.Client() == nil || tok == "" {
									return
								}
								app.Push.Register(protocol.PushDevice{Token: tok, EndpointURL: strings.TrimSpace(pushEndpoint.GetUntracked())}, func(err error) {
									if err != nil {
										app.NotifyError(err.Error())
										return
									}
									pushToken.Set("")
									pushEndpoint.Set("")
									app.NotifyInfo(locales.PushDeviceRegistered(cx))
								})
							},
						},
						motion.Action{
							TextFunc: func() string { return locales.PushSendTest(cx) },
							Icon:     lucide.Bell,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if app.Client() == nil {
									return
								}
								app.Push.Test(locales.PushTestTitle(cx), locales.PushTestBody(cx), func(sent int, err error) {
									if err != nil {
										app.NotifyError(err.Error())
										return
									}
									app.NotifyInfo(locales.PushTestSent(cx, sent))
								})
							},
						},
					},
				},
				core.Show{
					When: func() bool { return len(app.PushDevices.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(12)},
							Children: []core.Node{theme.Textf(func() string { return locales.PushDevicesEmpty(cx) }, 12, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.PushDevices.Get, func(d protocol.PushDevice) string { return d.Token },
							func(cx *core.Scope, item func() protocol.PushDevice, _ func() int) core.Node {
								return motion.FormRow{
									TitleFunc:  func() string { return item().Token },
									DetailFunc: func() string { return item().EndpointURL },
									Control: motion.IconButton{
										Icon:      lucide.Trash,
										Size:      24,
										LabelFunc: func() string { return locales.ActionDelete(cx) },
										OnPress: func() {
											app.Push.Unregister(item().Token, func(err error) {
												if err != nil {
													app.NotifyError(err.Error())
												}
											})
										},
									},
								}
							})
					},
				},
			},
		},
	}
}
