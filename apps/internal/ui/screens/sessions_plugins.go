package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsPlugins is Settings → Plugins, which manages daemon-hosted plugins: source install (directory, Git, npm), the global switch, per-plugin status, hooks, settings forms, panels, actions, updates and logs.
func settingsPlugins(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sourceInput := core.NewSignal(cx, "")
	// installing says which plugin is being installed: "source" for the one typed in, or its key in the directory.
	installing := core.NewSignal(cx, "")
	editingPluginID := core.NewSignal(cx, "")
	detailPluginID := core.NewSignal(cx, "")
	binaryPathInput := core.NewSignal(cx, "")
	// opened counts what closed or opened the settings, so that an answer finds only the form that asked for it.
	opened := 0
	// The next computer may have the same plugin. Settings read from one are not to be saved on the other.
	onHostChange(cx, app, func() {
		opened++
		editingPluginID.Set("")
		detailPluginID.Set("")
	})

	openPluginSettings := func(pluginID string) {
		if editingPluginID.GetUntracked() == pluginID {
			editingPluginID.Set("")
			return
		}
		editingPluginID.Set(pluginID)
		binaryPathInput.Set("")
		opened++
		asked := opened
		if p, ok := findPlugin(app, pluginID); ok && len(p.Settings) > 0 {
			return
		}
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if vals, err := cl.GetPluginSettings(ctx, pluginID); err == nil {
				if bp, _ := vals["binaryPath"].(string); bp != "" {
					// The saved path fills the field only while this plugin's settings are still open and nothing was typed meanwhile.
					app.Scope.Post(func() {
						if opened == asked && editingPluginID.GetUntracked() == pluginID && binaryPathInput.GetUntracked() == "" {
							binaryPathInput.Set(bp)
						}
					})
				}
			}
		}()
	}
	openDetail := func(pluginID string) {
		if detailPluginID.GetUntracked() == pluginID {
			detailPluginID.Set("")
			return
		}
		detailPluginID.Set(pluginID)
	}

	savePluginSettings := func() {
		cl := app.AskedClient()
		pid := editingPluginID.GetUntracked()
		if cl == nil || pid == "" {
			return
		}
		bp, asked := strings.TrimSpace(binaryPathInput.GetUntracked()), opened
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := cl.SavePluginSettings(ctx, pid, map[string]any{"binaryPath": bp}); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				// Other settings may have been opened since, also those of the same plugin on another computer.
				if opened == asked && editingPluginID.GetUntracked() == pid {
					editingPluginID.Set("")
				}
				app.NotifyInfo(pid + ": " + locales.ActionSave(cx))
			})
		}()
	}

	install := func(what string, req protocol.PluginSourceInstallRequest, done func()) {
		cl := app.AskedClient()
		if cl == nil || installing.GetUntracked() != "" {
			return
		}
		installing.Set(what)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			p, err := cl.InstallPluginSource(ctx, req)
			app.Scope.Post(func() {
				installing.Set("")
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				done()
				if p.Chat != nil {
					app.NotifyInfo(locales.PluginsInstalledToast(cx) + ". " + locales.PluginsChat(cx, p.Chat.Service))
					return
				}
				app.NotifyInfo(locales.PluginsInstalledToast(cx))
			})
			app.RefreshAll()
		}()
	}

	installSource := func() {
		if src := strings.TrimSpace(sourceInput.GetUntracked()); src != "" {
			install("source", protocol.PluginSourceInstallRequest{Source: src}, func() { sourceInput.Set("") })
		}
	}
	installListed := func(e protocol.PluginCatalogEntry) { install("listed "+e.ID, e.InstallRequest(), func() {}) }

	globalOn, globalPressed, globalFailed := PressedSwitch(cx, func() bool { return app.DaemonConfig.Get().PluginsEnabled })
	setGlobal := func(on bool) {
		cl := app.AskedClient()
		if cl == nil {
			return
		}
		globalPressed(on)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := cl.SetPluginsEnabled(ctx, on); err != nil {
				app.Scope.Post(func() {
					globalFailed()
					app.NotifyError(err.Error())
				})
			}
			app.RefreshAll()
		}()
	}

	installed := func() []protocol.PluginManifest {
		var out []protocol.PluginManifest
		for _, p := range app.Plugins.Get() {
			if p.Source != "builtin" {
				out = append(out, p)
			}
		}
		return out
	}
	builtins := func() []protocol.PluginManifest {
		var out []protocol.PluginManifest
		for _, p := range app.Plugins.Get() {
			if p.Source == "builtin" {
				out = append(out, p)
			}
		}
		return out
	}

	toggleSwitch := func(cx *core.Scope, item func() protocol.PluginManifest) core.Node {
		checked, pressed, failed := PressedSwitch(cx, func() bool { return item().Enabled })
		return motion.Switch{
			TestID:    "plugin-toggle-" + item().ID,
			LabelFunc: func() string { return item().Name },
			Checked:   checked,
			OnChange: func(on bool) {
				cl := app.AskedClient()
				if cl == nil {
					return
				}
				pressed(on)
				id := item().ID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					if _, err := cl.TogglePlugin(ctx, id, on); err != nil {
						app.Scope.Post(func() {
							failed()
							app.NotifyError(err.Error())
						})
					}
					app.RefreshAll()
				}()
			},
		}
	}

	pluginList := func(items func() []protocol.PluginManifest, title func() string, testID string, isInstalled bool) core.Node {
		return core.Show{
			When: func() bool { return len(items()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return motion.FormSection{
					TestID:    testID,
					TitleFunc: title,
					Children: []core.Node{
						core.Each(items, func(p protocol.PluginManifest) string { return p.ID },
							func(cx *core.Scope, item func() protocol.PluginManifest, _ func() int) core.Node {
								controls := []core.Node{}
								if isInstalled {
									controls = append(controls, pluginRowControls(cx, app, item, func(id string) bool { return detailPluginID.Get() == id }, openDetail, openPluginSettings)...)
								} else if item().Metadata["hasSettings"] == "true" {
									controls = append(controls, motion.IconButton{
										TestID:    "plugin-settings-" + item().ID,
										Icon:      lucide.Settings,
										Size:      26,
										LabelFunc: func() string { return locales.PluginsSettingsTitle(cx) },
										OnPress:   func() { openPluginSettings(item().ID) },
									})
								}
								controls = append(controls, toggleSwitch(cx, item))
								if isInstalled {
									controls = append(controls, motion.IconButton{
										TestID:    "plugin-remove-" + item().ID,
										Icon:      lucide.Trash,
										Size:      26,
										LabelFunc: func() string { return locales.SessionDelete(cx) },
										OnPress: func() {
											cl := app.AskedClient()
											if cl == nil {
												return
											}
											id := item().ID
											if detailPluginID.GetUntracked() == id {
												detailPluginID.Set("")
											}
											// An open settings form of the removed plugin would otherwise stay, falling back to the binary path form once the plugin is gone.
											if editingPluginID.GetUntracked() == id {
												editingPluginID.Set("")
											}
											go func() {
												ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
												defer cancel()
												if err := cl.RemovePlugin(ctx, id); err != nil {
													app.Scope.Post(func() { app.NotifyError(err.Error()) })
												}
												app.RefreshAll()
											}()
										},
									})
								}
								control := controls[0]
								if len(controls) > 1 {
									control = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: controls}
								}
								return motion.FormRow{
									TitleFunc: func() string { return item().Name + " v" + item().Version },
									DetailFunc: func() string {
										p := item()
										if p.StatusError != "" {
											return p.StatusError
										}
										return pluginAbout(cx, p)
									},
									Control: control,
								}
							}),
					},
				}
			},
		}
	}

	compact := compactMemo(cx)
	return core.View{
		TestID: "settings-plugins",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			motion.FormSection{
				TitleFunc: func() string { return locales.SettingsPluginInstall(cx) },
				Children: []core.Node{
					settingItem(cx, app, "plugins.install", core.View{
						Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.All(12)},
						StyleFunc: func() core.Style {
							if compact.Get() {
								return core.Style{Wrap: core.Wrap}
							}
							return core.Style{}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1},
								StyleFunc: func() core.Style {
									if compact.Get() {
										return core.Style{MinWidth: core.Pt(200)}
									}
									return core.Style{}
								},
								Children: []core.Node{
									motion.Input{
										NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
										TestID:          "plugin-dir-input",
										Value:           sourceInput.Get,
										OnChange:        sourceInput.Set,
										PlaceholderFunc: func() string { return locales.PluginsSourcePlaceholder(cx) },
										LabelFunc:       func() string { return locales.PluginsSourceLabel(cx) },
										OnSubmit:        func(string) { installSource() },
									},
								},
							},
							motion.Action{
								TestID:   "plugin-install-btn",
								TextFunc: func() string { return locales.SettingsPluginInstall(cx) },
								Variant:  ui.ButtonPrimary,
								Busy:     func() bool { return installing.Get() == "source" },
								Disabled: func() bool { return installing.Get() != "" },
								OnPress:  installSource,
							},
						},
					}),
					core.Show{When: app.CanFindPlugins, Then: func(cx *core.Scope) core.Node { return pluginDirectory(cx, app, installing.Get, installListed) }},
					hostValues{app, []core.Node{settingItem(cx, app, "plugins.enabled", motion.FormRow{
						TitleFunc:  func() string { return locales.PluginsGlobalTitle(cx) },
						DetailFunc: func() string { return locales.PluginsGlobalDetail(cx) },
						Control: motion.Switch{
							TestID:    "plugin-global-switch",
							LabelFunc: func() string { return locales.PluginsGlobalTitle(cx) },
							Checked:   globalOn,
							OnChange:  setGlobal,
						},
					})}},
				},
			},
			core.Show{
				When: func() bool { return len(app.Plugins.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							theme.Textf(func() string { return locales.SettingsPluginEmpty(cx) }, 13, ui.Regular, colors.Muted),
						},
					}
				},
			},
			pluginList(installed, func() string { return locales.PluginsInstalledSection(cx) }, "plugins-installed", true),
			core.Each(func() []string { return singleKey(editingPluginID.Get()) }, func(k string) string { return k },
				func(cx *core.Scope, key func() string, _ func() int) core.Node {
					id := key()
					if p, ok := findPlugin(app, id); ok && len(p.Settings) > 0 {
						return pluginSettingsForm(cx, app, id, func() {
							if editingPluginID.GetUntracked() == id {
								editingPluginID.Set("")
							}
						})
					}
					return motion.FormSection{
						TitleFunc: func() string { return locales.PluginsSettingsTitle(cx) + " · " + id },
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(12)},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1},
										Children: []core.Node{
											motion.Input{
												NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
												TestID:          "plugin-settings-binary-input",
												Value:           binaryPathInput.Get,
												OnChange:        binaryPathInput.Set,
												PlaceholderFunc: func() string { return locales.PluginsBinaryPath(cx) },
												LabelFunc:       func() string { return locales.PluginsBinaryPath(cx) },
											},
										},
									},
									motion.Action{
										TestID:   "plugin-settings-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress:  savePluginSettings,
									},
									motion.Action{
										TextFunc: func() string { return locales.ActionCancel(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { editingPluginID.Set("") },
									},
								},
							},
						},
					}
				}),
			core.Each(func() []pluginRevision {
				id := detailPluginID.Get()
				if id == "" {
					return nil
				}
				// An update brings other panels and buttons.
				rev := pluginRevision{id: id}
				if p, ok := findPlugin(app, id); ok && p.Installation != nil {
					rev.revision = p.Installation.Revision
				}
				return []pluginRevision{rev}
			}, func(r pluginRevision) pluginRevision { return r },
				func(cx *core.Scope, item func() pluginRevision, _ func() int) core.Node {
					return pluginDetail(cx, app, item().id)
				}),
			pluginList(builtins, func() string { return locales.PluginsBuiltinSection(cx) }, "plugins-builtin", false),
		},
	}
}

// PressedSwitch is the value of a switch the daemon owns: after a press it shows the pressed value until actual agrees, so a second press before the daemon's answer flips the switch back instead of repeating the first. failed hands the switch back to actual when the request did not go through.
func PressedSwitch(cx *core.Scope, actual func() bool) (checked func() bool, pressed func(bool), failed func()) {
	want := core.NewSignal[*bool](cx, nil)
	cx.Effect(func() {
		if w := want.Get(); w != nil && *w == actual() {
			cx.Untrack(func() { want.Set(nil) })
		}
	})
	checked = func() bool {
		if w := want.Get(); w != nil {
			return *w
		}
		return actual()
	}
	return checked, func(on bool) { want.Set(&on) }, func() { want.Set(nil) }
}

// pluginAbout says what a plugin does. The daemon describes its own plugins in English, so the app says it in the user's language.
func pluginAbout(cx *core.Scope, p protocol.PluginManifest) string {
	if p.Source != "builtin" {
		return p.Description
	}
	switch p.ID {
	case "cloudflared-tunnel":
		return locales.SettingsPluginCloudflared(cx)
	case "tailscale-funnel":
		return locales.SettingsPluginFunnel(cx)
	case "worktree-include":
		return locales.SettingsPluginWorktreeInclude(cx)
	}
	switch p.Metadata["kind"] {
	case "provider":
		return locales.SettingsPluginAgent(cx, strings.TrimSuffix(p.Name, " Provider"))
	case "usage":
		return locales.SettingsPluginUsage(cx, strings.TrimSuffix(p.Name, " Usage"))
	}
	return p.Description
}
