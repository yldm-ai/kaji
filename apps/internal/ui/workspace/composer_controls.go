package workspace

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotRecipient is shared by the task bar and the first turn in an existing checkout.
func BotRecipient(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := ui.ColorsOf(cx)
	name := func() string {
		if b := app.Bots.SessionBot(); b != nil {
			return b.Name
		}
		return locales.BotsSettingsPrimaryBot(cx)
	}
	return motion.Menu{TestID: id, LabelFunc: name, Face: motion.MenuFace{
		TestID:    id + "-face",
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(5, 7), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)},
		StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
		Children:  []core.Node{theme.Icon(lucide.Bot, 15, colors.Muted), core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)}, theme.Icon(lucide.ChevronDown, 11, colors.Muted)},
	}, Children: []core.Node{
		core.Each(func() []protocol.Bot { return app.Bots.ProjectBots(app.Bots.HomeProjectID()) }, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
			return motion.MenuItem{
				TestID: id + "-" + item().Handle, TextFunc: func() string { return item().Name },
				Disabled: func() bool { return item().Paused },
				Checked:  func() bool { b := app.Bots.SessionBot(); return b != nil && b.ID == item().ID },
				OnSelect: func() { app.Home.ChooseBot(item()) },
			}
		}),
	}}
}

// ComposerConfigMenu is the composer's session configuration chip (session.config): the chip names the provider, model, thinking effort and mode, and its menu picks the provider, and in submenus the model, mode, thinking effort, each of the provider's own options (Paseo composer/session-controls) and the profile, all driven by the provider snapshot. room measures the accessory row including the attach button. A custom face replaces the chip.
func ComposerConfigMenu(cx *core.Scope, app *state.AppState, room func() core.Points, face *motion.MenuFace) core.Node {
	colors := ui.ColorsOf(cx)
	open := app.Chat.ConfigOpen
	choose := func(apply func()) func() {
		return func() {
			open.Set(false)
			apply()
		}
	}

	description := func(text func() string) core.Text {
		detail := core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)}
		if !app.Workbench() {
			detail.Style.MaxWidth = core.Pct(55)
			detail.MaxLines = 2
		}
		return detail
	}
	provider := func() *protocol.ProviderSnapshotEntry { return app.ComposerProviderEntry() }
	model := func() *protocol.AgentModelDefinition { return app.ComposerModelEntry() }

	providerLabel := func() string {
		if p := provider(); p != nil {
			return reviewdata.NonEmpty(p.Label, p.Provider)
		}
		return app.ComposerProvider.Get()
	}
	modelLabel := func() string {
		if m := model(); m != nil {
			return m.Label
		}
		if cur := app.ComposerModel.Get(); cur != "" {
			return cur
		}
		return locales.ComposerModelDefault(cx)
	}
	modes := func() []protocol.SessionMode {
		if p := provider(); p != nil {
			return p.Modes
		}
		return nil
	}
	modeLabel := func() string {
		cur := app.ComposerMode.Get()
		for _, m := range modes() {
			if m.ID == cur {
				return m.Label
			}
		}
		if cur == "" {
			return locales.ComposerModelDefault(cx)
		}
		return cur
	}
	thinking := func() []protocol.AgentSelectOption {
		if m := model(); m != nil {
			return m.ThinkingOptions
		}
		return nil
	}
	thinkLabel := func() string {
		cur := app.ComposerThinking.Get()
		for _, o := range thinking() {
			if o.ID == cur {
				return o.Label
			}
		}
		return reviewdata.NonEmpty(cur, locales.ComposerModelDefault(cx))
	}
	controls := func() []protocol.AgentOptionControl {
		p := provider()
		if p == nil {
			return nil
		}
		modelID := ""
		if m := model(); m != nil {
			modelID = m.ID
		}
		return state.ControlsForModel(*p, modelID)
	}
	profileLabel := func() string {
		return cmp.Or(app.ComposerProfile(), locales.ComposerModelDefault(cx))
	}
	// Keep the full provider and permission in the accessible name even on a split pane.
	// Show the nested picker only when the composer has no room for the standalone control.
	quickEffort := func() bool { return app.Workbench() && room != nil && room() >= 330 && len(thinking()) > 1 }
	effortItems := func(prefix string, selectOption func(string)) core.Node {
		return core.Each(thinking, func(o protocol.AgentSelectOption) string { return o.ID },
			func(cx *core.Scope, item func() protocol.AgentSelectOption, _ func() int) core.Node {
				return motion.MenuItem{
					TestID:   prefix + item().ID,
					TextFunc: func() string { return item().Label },
					Checked:  func() bool { return app.ComposerThinking.Get() == item().ID },
					OnSelect: func() { selectOption(item().ID) },
				}
			})
	}
	recipient := func() *protocol.Bot {
		if app.SelectedSessionID.Get() != "" {
			return nil
		}
		return app.Bots.ProjectBot(app.Bots.WorkspaceProjectID())
	}
	summary := func(compact bool) string {
		parts := []string{providerLabel(), modelLabel()}
		if compact && model() != nil && modelLabel() != "" {
			parts = parts[1:]
		}
		if b := recipient(); b != nil {
			parts = append([]string{b.Name}, parts...)
		}
		if options := thinking(); len(options) > 1 && (!compact || !quickEffort()) {
			cur := app.ComposerThinking.Get()
			if i := slices.IndexFunc(options, func(o protocol.AgentSelectOption) bool { return o.ID == cur }); i >= 0 {
				parts = append(parts, options[i].Label)
			}
		}
		if !compact && len(modes()) > 0 {
			parts = append(parts, modeLabel())
		}
		return strings.Join(parts, " · ")
	}

	// Reserve 28 points for the attachment button. Keep the full configuration in the accessible name at every width.
	narrow := func() bool {
		if room == nil || room() == 0 {
			return false
		}
		if app.Workbench() {
			return room() < 138
		}
		return room() < 96
	}
	wide := func() bool { return !app.Workbench() || room == nil || room() >= 268 }
	if face == nil {
		var mode core.Node = core.Group{}
		if app.Workbench() {

			mode = core.Show{When: func() bool { return wide() && len(modes()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "composer-mode-label", ContentFunc: modeLabel, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: ui.Medium, FlexShrink: core.NoShrink, MaxWidth: core.Pt(120), Padding: core.Symmetric(3, 7), CornerRadius: 6}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted(), Background: colors.Background()} }}
			}}
		}
		face = &motion.MenuFace{
			TestID: "composer-config-face",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 8), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100), Overflow: core.Hidden},
			StyleFunc: func() core.Style {
				s := core.Style{Hover: &core.Style{Background: colors.Hover()}}
				if narrow() {
					s.Padding = core.Symmetric(5, 3)
					s.Gap = 3
				}
				return s
			},
			Children: []core.Node{
				// SVGFunc keeps the chip's brand mark in step with the selected provider.
				core.Icon{
					SVGFunc: func() *core.SVG {
						if p := provider(); p != nil {
							return theme.ProviderIconSVG(p.Provider, p.Extends, cx.Dark())
						}
						return theme.ProviderIconSVG(app.ComposerProvider.Get(), "", cx.Dark())
					},
					Style:     core.Style{Width: core.Pt(13), Height: core.Pt(13), FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
				},
				core.Show{When: func() bool { return !narrow() }, Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return summary(app.Workbench()) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					}
				}},
				mode,
				// What subagents run shows only when it differs from this session.
				core.Show{When: func() bool { return !narrow() && wide() && subagentModelLabel(app) != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "composer-subagents-chosen",
						ContentFunc: func() string { return locales.ComposerSubagents(cx, subagentModelLabel(app)) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(2), MinWidth: core.Pt(0)},
						StyleFunc:   theme.Colored(colors.Muted),
					}
				}},
				theme.Icon(lucide.ChevronDown, 11, colors.Muted),
			},
		}
	}
	var providers core.Node = core.Each(func() []protocol.ProviderSnapshotEntry {
		var out []protocol.ProviderSnapshotEntry
		for _, p := range app.Providers.Get() {
			if p.Enabled {
				out = append(out, p)
			}
		}
		return out
	}, func(p protocol.ProviderSnapshotEntry) string { return p.Provider },
		func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
			return motion.MenuItem{
				TestID:   "composer-provider-" + item().Provider,
				Icon:     theme.ProviderIcon(cx, item().Provider, item().Extends),
				TextFunc: func() string { return reviewdata.NonEmpty(item().Label, item().Provider) },
				Checked:  func() bool { return app.ComposerProvider.Get() == item().Provider },
				Disabled: func() bool {
					return item().Status == protocol.ProviderStatusUnavailable && item().Provider != app.ComposerProvider.Get()
				},
				OnSelect: choose(func() { app.SelectComposerProvider(item().Provider) }),
			}
		})
	if !app.Workbench() {
		providers = motion.Submenu{
			TestID:   "composer-provider",
			TextFunc: func() string { return fmt.Sprintf("%s: %s", locales.ComposerProvider(cx), providerLabel()) },
			Icon:     lucide.Server,
			BackFunc: func() string { return locales.ShellBack(cx) },
			Children: []core.Node{providers},
		}
	}
	config := motion.Menu{
		TestID: "composer-config",
		LabelFunc: func() string {
			if app.Workbench() {
				return locales.ComposerSessionConfig(cx) + ", " + summary(false)
			}
			return locales.ComposerSessionConfig(cx)
		},
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Placement:    core.PlaceTop,
		Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}},
		Face:         *face,
		Children: []core.Node{
			core.Show{When: func() bool { return app.SelectedSessionID.Get() == "" && app.Bots.BotSessions() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{core.Each(func() []protocol.Bot { return app.Bots.ProjectBots(app.Bots.WorkspaceProjectID()) }, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
					return motion.MenuItem{
						TestID: "composer-bot-" + item().Handle, Icon: lucide.Bot, TextFunc: func() string { return item().Name },
						Disabled: func() bool { return item().Paused },
						Checked:  func() bool { b := recipient(); return b != nil && b.ID == item().ID },
						OnSelect: choose(func() {
							app.Bots.ChooseRecipient(core.Untracked(cx, app.Bots.WorkspaceProjectID), item().ID)
							app.SelectModel(item().Provider, item().Model)
						}),
					}
				}), ui.MenuSeparator{}}
			}},
			providers,
			ui.MenuSeparator{},

			motion.Submenu{
				TestID:   "composer-model",
				TextFunc: func() string { return locales.ShellSwitchModel(cx, modelLabel()) },
				Icon:     lucide.Sparkles,
				BackFunc: func() string { return locales.ShellBack(cx) },
				Children: []core.Node{
					core.Show{When: func() bool { return len(app.FavoriteModels()) > 0 }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							ui.MenuLabel{Text: locales.ModelFavorites(cx)},
							core.Each(app.FavoriteModels, state.FavoriteModel.Key, func(cx *core.Scope, item func() state.FavoriteModel, _ func() int) core.Node {
								f := core.Untracked(cx, item)
								return motion.MenuItem{
									TestID:   "composer-favorite-" + f.Model.ID,
									Icon:     theme.ProviderIcon(cx, f.Provider.Provider, f.Provider.Extends),
									TextFunc: func() string { return reviewdata.NonEmpty(item().Model.Label, f.Model.ID) },
									Checked: func() bool {
										m := model()
										return app.ComposerProvider.Get() == f.Provider.Provider && m != nil && m.ID == f.Model.ID
									},
									OnSelect: choose(func() { app.SelectModel(f.Provider.Provider, f.Model.ID) }),
								}
							}),
							ui.MenuSeparator{},
						}
					}},
					core.Each(func() []protocol.AgentModelDefinition {
						p := provider()
						if p == nil {
							return nil
						}
						return state.VisibleModels(*p, app.ComposerModel.Get())
					}, func(m protocol.AgentModelDefinition) string { return m.ID },
						func(cx *core.Scope, item func() protocol.AgentModelDefinition, _ func() int) core.Node {
							return motion.MenuItem{
								TestID:   "composer-model-" + item().ID,
								TextFunc: func() string { return item().Label },
								Checked: func() bool {
									m := model()
									return m != nil && m.ID == item().ID
								},
								OnSelect: choose(func() { app.SelectComposerModel(item().ID) }),
							}
						}),
					ui.MenuSeparator{},
					motion.MenuItem{
						TestID:   "composer-model-browser",
						TextFunc: func() string { return locales.ModelBrowserTitle(cx) + "…" },
						OnSelect: choose(func() { app.ModelBrowserOpen.Set(true) }),
					},
				},
			},

			core.Show{When: func() bool { return len(modes()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Submenu{
					TestID:   "composer-mode",
					TextFunc: func() string { return locales.ShellSwitchMode(cx, modeLabel()) },
					Icon:     lucide.Shield,
					BackFunc: func() string { return locales.ShellBack(cx) },
					Children: []core.Node{
						core.Each(modes, func(m protocol.SessionMode) string { return m.ID },
							func(cx *core.Scope, item func() protocol.SessionMode, _ func() int) core.Node {
								return motion.MenuItem{
									TestID:   "composer-mode-" + item().ID,
									TextFunc: func() string { return item().Label },
									Trailing: description(func() string { return modeDescription(cx, item()) }),
									Checked:  func() bool { return app.ComposerMode.Get() == item().ID },
									OnSelect: choose(func() { app.SelectComposerMode(item().ID) }),
								}
							}),
					},
				}
			}},

			allowedMenu(cx, app, choose),

			core.Show{When: func() bool { return !quickEffort() && len(thinking()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Submenu{
					TestID:   "composer-thinking",
					TextFunc: func() string { return locales.ShellSwitchThinking(cx, thinkLabel()) },
					Icon:     lucide.Brain,
					BackFunc: func() string { return locales.ShellBack(cx) },
					Children: []core.Node{
						effortItems("composer-thinking-", func(id string) { open.Set(false); app.SelectComposerThinking(id) }),
					},
				}
			}},

			subagentModelMenu(cx, app, choose),

			core.Each(controls, func(c protocol.AgentOptionControl) string { return c.Type + ":" + c.Key },
				func(cx *core.Scope, item func() protocol.AgentOptionControl, _ func() int) core.Node {
					if item().Type == "select" {
						return composerSelectControl(cx, app, item)
					}
					on := func() bool {
						v, _ := app.ComposerOptions.Get()[item().Key].(bool)
						return v
					}
					// A switch stays open, so several can be set at once.
					return motion.MenuItem{
						TestID:          "composer-option-" + item().Key,
						Icon:            controlIcon(item().Icon),
						TextFunc:        func() string { return item().Label },
						Trailing:        description(func() string { return item().Description }),
						Checked:         on,
						NoCloseOnSelect: true,
						OnSelect: func() {
							if on() {
								app.SetComposerOption(item().Key, nil)
							} else {
								app.SetComposerOption(item().Key, true)
							}
						},
					}
				}),

			core.Show{When: func() bool { return len(app.ApplicableProfiles()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Submenu{
					TestID:   "composer-profile",
					TextFunc: func() string { return fmt.Sprintf("%s: %s", locales.ProfilePickerLabel(cx), profileLabel()) },
					Icon:     lucide.UserCheck,
					BackFunc: func() string { return locales.ShellBack(cx) },
					Children: []core.Node{
						core.Show{
							// An existing session keeps the instructions it was created with, so only a new one can go without a profile.
							When: func() bool { return app.SelectedSessionID.Get() == "" },
							Then: func(cx *core.Scope) core.Node {
								return motion.MenuItem{
									TestID:   "composer-profile-none",
									TextFunc: func() string { return locales.ComposerModelDefault(cx) },
									Checked:  func() bool { return app.SelectedProfileID.Get() == "" },
									OnSelect: choose(func() { app.SelectedProfileID.Set("") }),
								}
							},
						},
						core.Each(app.ApplicableProfiles, func(p protocol.SessionProfile) string { return p.ID },
							func(cx *core.Scope, item func() protocol.SessionProfile, _ func() int) core.Node {
								return motion.MenuItem{
									TestID:   "composer-profile-" + item().ID,
									TextFunc: func() string { return item().Name },
									Checked:  func() bool { return app.UsesProfile(item()) },
									OnSelect: choose(func() { app.ApplyProfile(item()) }),
								}
							}),
					},
				}
			}},
		},
	}
	if !app.Workbench() {
		// Sheet submenus replace their parent rows in place. Keep every level scrollable above the keyboard.
		config.Children = []core.Node{core.Scroll{
			StyleFunc: func() core.Style {
				env := cx.Env()
				height := env.Window().Height - env.KeyboardHeight() - env.SafeArea().Top - env.SafeArea().Bottom
				return core.Style{MaxHeight: core.Pt(max(44, height*.85-16))}
			},
			Children: config.Children,
		}}
		return config
	}
	return core.Group{config, core.Show{When: quickEffort, Then: func(cx *core.Scope) core.Node {
		shown := core.NewSignal(cx, false)
		return motion.Menu{
			TestID: "composer-effort", Placement: core.PlaceTop,
			Open: shown.Get, OnOpenChange: func(v bool, _ base.Reason) { shown.Set(v) },
			LabelFunc: func() string { return locales.ShellSwitchThinking(cx, thinkLabel()) },
			Face: motion.MenuFace{
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 7), CornerRadius: 6, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
				Children: []core.Node{
					theme.Icon(lucide.Brain, 14, colors.Muted),
					core.Text{ContentFunc: thinkLabel, MaxLines: 1, Style: core.Style{MaxWidth: core.Pt(78), FontSize: 12, FontWeight: ui.Medium}, StyleFunc: theme.Colored(colors.Text)},
					theme.Icon(lucide.ChevronDown, 11, colors.Muted),
				},
			},
			Children: []core.Node{effortItems("composer-effort-", func(id string) { shown.Set(false); app.SelectComposerThinking(id) })},
		}
	}}}

}

// subagentModelLabel names what subagents run, "" while they run what their creator runs (tracked).
func subagentModelLabel(app *state.AppState) string {
	chosen := app.SubagentModel()
	if chosen.Provider == "" {
		return ""
	}
	if m := app.SubagentModelEntry(); m != nil {
		return m.Label
	}
	return cmp.Or(chosen.Model, chosen.Provider)
}

// subagentModelMenu picks what the sessions that sessions create run: what their creator runs, or a provider's model with its thinking level. It is a setting of the host, so it holds for every conversation there. choose closes the menu around it and applies a choice.
func subagentModelMenu(cx *core.Scope, app *state.AppState, choose func(func()) func()) core.Node {
	is := func(provider, model string) func() bool {
		return func() bool {
			c := app.SubagentModel()
			return c.Provider == provider && (provider == "" || c.Model == model)
		}
	}
	providers := func() []protocol.ProviderSnapshotEntry {
		var out []protocol.ProviderSnapshotEntry
		for _, p := range app.Providers.Get() {
			if p.Enabled && p.Status != protocol.ProviderStatusUnavailable {
				out = append(out, p)
			}
		}
		return out
	}
	thinking := func() []protocol.AgentSelectOption {
		if m := app.SubagentModelEntry(); m != nil {
			return m.ThinkingOptions
		}
		return nil
	}
	return core.Show{When: func() bool { return app.ServerInfo.Get().Features.ChildSessionModel }, Then: func(cx *core.Scope) core.Node {
		return motion.Submenu{
			TestID: "composer-subagents",
			Key:    "composer-subagents",
			TextFunc: func() string {
				return locales.ComposerSubagents(cx, cmp.Or(subagentModelLabel(app), locales.ComposerSubagentsFollow(cx)))
			},
			Icon:     lucide.Workflow,
			BackFunc: func() string { return locales.ShellBack(cx) },
			Children: []core.Node{
				ui.MenuLabel{Text: locales.ComposerSubagentsScope(cx, core.Untracked(cx, app.ActiveHostName))},
				motion.MenuItem{
					TestID:   "composer-subagents-follow",
					TextFunc: func() string { return locales.ComposerSubagentsFollow(cx) },
					Checked:  is("", ""),
					OnSelect: choose(func() { app.SelectSubagentModel(protocol.ChildSessionModel{}) }),
				},
				ui.MenuSeparator{},
				core.Each(providers, func(p protocol.ProviderSnapshotEntry) string { return p.Provider }, func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
					id := core.Untracked(cx, item).Provider
					return motion.Submenu{
						TestID:   "composer-subagents-" + id,
						Key:      "composer-subagents-" + id,
						TextFunc: func() string { return reviewdata.NonEmpty(item().Label, id) },
						Icon:     theme.ProviderIcon(cx, id, core.Untracked(cx, item).Extends),
						BackFunc: func() string { return locales.ShellBack(cx) },
						Children: []core.Node{
							core.Each(func() []protocol.AgentModelDefinition { return state.VisibleModels(item(), app.SubagentModel().Model) }, func(m protocol.AgentModelDefinition) string { return m.ID }, func(cx *core.Scope, model func() protocol.AgentModelDefinition, _ func() int) core.Node {
								mid := core.Untracked(cx, model).ID
								return motion.MenuItem{
									TestID:   "composer-subagents-" + id + "-" + mid,
									TextFunc: func() string { return model().Label },
									Checked:  is(id, mid),
									OnSelect: choose(func() { app.SelectSubagentModel(protocol.ChildSessionModel{Provider: id, Model: mid}) }),
								}
							}),
						},
					}
				}),
				core.Show{When: func() bool { return len(thinking()) > 0 }, Then: func(cx *core.Scope) core.Node { return ui.MenuSeparator{} }},
				core.Each(thinking, func(o protocol.AgentSelectOption) string { return o.ID }, func(cx *core.Scope, item func() protocol.AgentSelectOption, _ func() int) core.Node {
					id := core.Untracked(cx, item).ID
					return motion.MenuItem{
						TestID:   "composer-subagents-thinking-" + id,
						TextFunc: func() string { return item().Label },
						Checked:  func() bool { return app.SubagentModel().ThinkingOption == id },
						OnSelect: choose(func() {
							m := app.DaemonConfig.GetUntracked().ChildSessionModel
							m.ThinkingOption = id
							app.SelectSubagentModel(m)
						}),
					}
				}),
			},
		}
	}}
}

// composerSelectControl is the submenu of a provider option with choices, named by its current choice.
func composerSelectControl(cx *core.Scope, app *state.AppState, item func() protocol.AgentOptionControl) core.Node {
	open := app.Chat.ConfigOpen
	current := func() string {
		c := item()
		if v, ok := app.ComposerOptions.Get()[c.Key].(string); ok && v != "" {
			return v
		}
		if d, ok := c.DefaultValue.(string); ok {
			return d
		}
		return ""
	}
	return motion.Submenu{
		TestID: "composer-option-" + core.Untracked(cx, item).Key,
		TextFunc: func() string {
			c, cur := item(), current()
			for _, ch := range c.Choices {
				if ch.Value == cur {
					return fmt.Sprintf("%s: %s", c.Label, ch.Label)
				}
			}
			return c.Label
		},
		Icon:     func() *core.SVG { return controlIcon(item().Icon)() },
		BackFunc: func() string { return locales.ShellBack(cx) },
		Children: []core.Node{
			core.Each(func() []protocol.AgentOptionChoice { return item().Choices }, func(ch protocol.AgentOptionChoice) string { return ch.Value },
				func(cx *core.Scope, choice func() protocol.AgentOptionChoice, _ func() int) core.Node {
					return motion.MenuItem{
						TestID:   "composer-option-" + item().Key + "-" + choice().Value,
						TextFunc: func() string { return choice().Label },
						Checked:  func() bool { return current() == choice().Value },
						OnSelect: func() {
							open.Set(false)
							if d, ok := item().DefaultValue.(string); ok && d == choice().Value {
								app.SetComposerOption(item().Key, nil)
								return
							}
							app.SetComposerOption(item().Key, choice().Value)
						},
					}
				}),
		},
	}
}

// controlIcon maps a provider control's icon name (Paseo uses lucide names) to an icon.
func controlIcon(name string) func() *core.SVG {
	switch name {
	case "zap":
		return lucide.Zap
	case "workflow", "Workflow":
		return lucide.Workflow
	case "list-todo":
		return lucide.ListTodo
	default:
		return lucide.SlidersHorizontal
	}
}

// allowedMenu lists what the user allowed for the rest of the session on show; picking an entry takes it back. It is absent while nothing is allowed.
func allowedMenu(cx *core.Scope, app *state.AppState, choose func(func()) func()) core.Node {
	colors := ui.ColorsOf(cx)
	rules := func() []protocol.PermissionRule {
		if ag := app.SelectedSession(); ag != nil {
			return ag.PermissionRules
		}
		return nil
	}
	name := func(cx *core.Scope, r protocol.PermissionRule) string {
		if r.Command == "" {
			return locales.PermissionRuleAny(cx, protocol.ToolLabel(r.Tool))
		}
		return strings.Join(strings.Fields(r.Command), " ")
	}
	return core.Show{When: func() bool { return len(rules()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return motion.Submenu{
			TestID: "composer-allowed",
			TextFunc: func() string {
				var names []string
				for _, r := range rules() {
					names = append(names, name(cx, r))
				}
				return locales.ComposerAllowed(cx, ClipLabel(strings.Join(names, ", "), 40))
			},
			Icon:     lucide.ShieldCheck,
			BackFunc: func() string { return locales.ShellBack(cx) },
			Children: []core.Node{
				core.Each(rules, func(r protocol.PermissionRule) string { return r.ID },
					func(cx *core.Scope, item func() protocol.PermissionRule, _ func() int) core.Node {
						return motion.MenuItem{
							TestID:   "composer-allowed-" + item().ID,
							TextFunc: func() string { return ClipLabel(name(cx, item()), 60) },
							Trailing: core.Text{ContentFunc: func() string { return locales.ComposerAllowedRevoke(cx) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)},
							OnSelect: choose(func() { app.RemovePermissionRule(app.SelectedSessionID.GetUntracked(), item().ID) }),
						}
					}),
			},
		}
	}}
}

// ClipLabel shortens a command or name of any length to n characters for a button or menu row.
func ClipLabel(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
