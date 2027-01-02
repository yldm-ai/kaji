package screens

import (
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
	"github.com/yldm-ai/kaji/packages/protocol"
)

// providerDetailDialog shows one provider's enablement, model curation, catalog refresh, update check/update, diagnostics and removal (Paseo provider-settings/internal/provider-detail.tsx).
// providerActions are the provider list's install and custom-path actions, which a phone reaches from the provider's details instead of its row.
type providerActions struct {
	install    func(id string)
	editBinary func(id string)
}

func providerDetailDialog(cx *core.Scope, app *state.AppState, providerID *core.Signal[string], actions providerActions) core.Node {
	compact := compactMemo(cx)
	inventory := func() bool { return relayInventory.Use(cx) || compact.Get() }
	colors := ui.ColorsOf(cx)
	busy := core.NewSignal(cx, "")
	failure := core.NewSignal(cx, "")
	success := core.NewSignal(cx, "")
	diagnostic := core.NewSignal(cx, "")
	check := core.NewSignal[*protocol.ProviderUpdateCheck](cx, nil)

	entry := func() *protocol.ProviderSnapshotEntry { return app.ProviderByID(providerID.Get()) }
	// kajiAgentID is the provider whose model service is set up here, "" for one that runs a program.
	kajiAgentID := core.NewMemo(cx, func() string {
		if p := entry(); p != nil && p.IsKajiAgent() {
			return p.Provider
		}
		return ""
	})
	// accountID is the provider that signs in here, "" for one that does not.
	accountID := core.NewMemo(cx, func() string {
		if p := entry(); p != nil && (p.AccountDir != "" || p.BinaryPath != "" && signsIn(p.Provider)) {
			return p.Provider
		}
		return ""
	})
	isNSGoBot := func() bool { p := entry(); return p != nil && p.IsNSGoBot() }
	hasFacts := func() bool { p := entry(); return p != nil && usesModelFacts(app, *p) }
	// facts are the price and the context of the model that is being edited.
	facts := newModelFactsDraft(cx)
	// models keeps the rows of the provider while the host reads its models again, which it does after each save: without them a field loses the focus in the middle of a word.
	var known []protocol.AgentModelDefinition
	knownOf := ""
	// byHand are the models that were listed by hand since the dialog opened. They need no answer of the service, so one that is added or removed while the host reads shows at once.
	byHand := map[string]bool{}
	models := func() []protocol.AgentModelDefinition {
		p := entry()
		if p == nil {
			return nil
		}
		if len(known) == 0 || p.Provider != knownOf || !p.CatalogPending || p.CatalogError != "" {
			known, knownOf = p.Models, p.Provider
		}
		conf := app.DaemonConfig.Get().Providers[p.Provider]
		for _, m := range conf.AdditionalModels {
			byHand[m.ID] = true
		}
		if !p.CatalogPending {
			return known
		}
		rows := slices.DeleteFunc(slices.Clone(known), func(m protocol.AgentModelDefinition) bool {
			return byHand[m.ID] && !conf.HasAddedModel(m.ID)
		})
		for _, m := range p.Models {
			if conf.HasAddedModel(m.ID) && !slices.ContainsFunc(rows, func(row protocol.AgentModelDefinition) bool { return row.ID == m.ID }) {
				rows = append(rows, m)
			}
		}
		return rows
	}
	needsNoProgram := func() bool { p := entry(); return p != nil && p.NeedsNoProgram() }
	// report puts the error of an action, or none as it starts, in place of what the last one said.
	report := func(err string) {
		failure.Set(err)
		success.Set("")
	}
	// opening counts the providers the dialog showed. opened and begin return whether it still shows the one an action began for, as a late answer says nothing about the next.
	opening := 0
	opened := func() (still func() bool) {
		began := opening
		return func() bool { return opening == began }
	}
	begin := func(action string) (still func() bool) {
		busy.Set(action)
		report("")
		return opened()
	}
	reset := func() {
		opening++
		busy.Set("")
		facts.close()
		report("")
		diagnostic.Set("")
		check.Set(nil)
	}
	close := func() {
		providerID.Set("")
		reset()
	}
	isShown := func(modelID string) bool {
		p := entry()
		if p == nil {
			return false
		}
		if len(p.ShownModels) == 0 {
			return true
		}
		for _, id := range p.ShownModels {
			if id == modelID {
				return true
			}
		}
		return false
	}
	toggleShown := func(modelID string, on bool) {
		p := entry()
		if p == nil {
			return
		}
		var next []string
		listed := models()
		for _, m := range listed {
			shown := isShown(m.ID)
			if m.ID == modelID {
				shown = on
			}
			if shown {
				next = append(next, m.ID)
			}
		}
		if len(next) == len(listed) {
			next = nil
		}
		id := p.Provider
		app.SaveProviderConf(id, func(c *protocol.ProviderUserConf) { c.ShownModels = next })
	}
	versionDetail := func() string {
		p := entry()
		if p == nil {
			return ""
		}
		parts := []string{}
		if p.Extends != "" {
			name := p.Extends
			if b := app.ProviderByID(name); b != nil && b.Label != "" {
				name = b.Label
			}
			parts = append(parts, locales.ProviderBasedOn(cx, name))
		}
		if p.BinaryPath != "" {
			parts = append(parts, tildePath(p.BinaryPath))
		}
		if p.Version != "" {
			parts = append(parts, p.Version)
		}
		if len(parts) == 0 {
			return p.Description
		}
		return strings.Join(parts, " · ")
	}
	updateText := func() string {
		c := check.Get()
		if c == nil {
			if p := entry(); p != nil && p.UpdateAvailable {
				return locales.ProviderUpdateAvailable(cx, p.LatestVersion)
			}
			return ""
		}
		switch c.Status {
		case "available":
			return locales.ProviderUpdateAvailable(cx, c.LatestVersion)
		case "current":
			return locales.ProviderUpToDate(cx)
		default:
			return locales.ProviderUpdateUnknown(cx) + ": " + c.Message
		}
	}
	canUpdate := func() bool {
		if c := check.Get(); c != nil {
			return c.CanUpdate && c.Status == "available"
		}
		p := entry()
		return p != nil && p.UpdateAvailable
	}

	actionButton := func(testID string, icon func() *core.SVG, text func() string, onPress func()) core.Node {
		return motion.Action{
			TestID:   testID,
			Icon:     icon,
			TextFunc: text,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: func() bool { return busy.Get() != "" },
			OnPress:  onPress,
		}
	}

	return motion.Dialog{
		TestID: "provider-detail-dialog",
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(540, w-40))}
			}
			return core.Style{}
		},
		Open: func() bool { return providerID.Get() != "" && entry() != nil },
		TitleFunc: func() string {
			if p := entry(); p != nil && p.Label != "" {
				return p.Label
			}
			return providerID.Get()
		},
		DescriptionFunc: versionDetail,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				close()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12},
				Children: []core.Node{
					motion.FormSection{
						Children: []core.Node{
							motion.FormRow{
								TitleFunc: func() string { return locales.ProviderEnabled(cx) },
								Control: motion.Switch{
									TestID:  "provider-enabled-switch",
									Checked: func() bool { p := entry(); return p != nil && p.Enabled },
									OnChange: func(on bool) {
										id := providerID.GetUntracked()
										app.SaveProviderConf(id, func(c *protocol.ProviderUserConf) { c.Disabled = !on })
									},
								},
							},
							core.Show{
								When: func() bool { return updateText() != "" },
								Then: func(cx *core.Scope) core.Node {
									return motion.FormRow{
										TitleFunc: updateText,
										Control: core.Show{
											When: canUpdate,
											Then: func(cx *core.Scope) core.Node {
												return motion.Action{
													TestID:   "provider-update-btn",
													Icon:     lucide.Download,
													TextFunc: func() string { return locales.ProviderUpdateRun(cx) },
													Variant:  ui.ButtonPrimary,
													Size:     ui.SizeSmall,
													Disabled: func() bool { return busy.Get() != "" },
													OnPress: func() {
														id := providerID.GetUntracked()
														still := begin("update")
														app.UpdateProviderCLI(id, func(res protocol.ProviderUpdateResult, err error) {
															if !still() {
																return
															}
															busy.Set("")
															diagnostic.Set(res.Output)
															if err != nil {
																report(app.UserError(err))
																return
															}
															check.Set(nil)
															success.Set(locales.ProviderUpToDate(cx))
														})
													},
												}
											},
										},
									}
								},
							},
						},
					},
					// Adding a service leads from one form to the next, so each has its own.
					core.Dynamic(func(cx *core.Scope) core.Node {
						if id := kajiAgentID.Get(); id != "" {
							form := KajiAgentServiceForm(cx, app, id, busy, opened, report)
							forms := core.Group{form}
							if app.ServerInfo.Get().Features.ModelPictures {
								forms = append(forms, pictureModelForm(cx, app, id))
							}
							if app.ServerInfo.Get().Features.AgentWeb {
								forms = append(forms, agentWebForm(cx, app, id))
							}
							return forms
						}
						return core.Group{}
					}),
					core.Show{
						When: isNSGoBot,
						Then: func(cx *core.Scope) core.Node {
							return nsgoBotForm(cx, app, providerID.GetUntracked(), busy, opened, report)
						},
					},
					// Adding an account leads from one sign-in to the next. A sign-in under way goes on when the list of agents changes.
					core.Dynamic(func(cx *core.Scope) core.Node {
						id := accountID.Get()
						if id == "" {
							return core.Group{}
						}
						return core.Untracked(cx, func() core.Node {
							return agentAccount(cx, app, *app.ProviderByID(id), busy, opened, func(action string) { begin(action) }, report)
						})
					}),
					core.Show{
						When: func() bool { p := entry(); return p != nil && protocol.ProviderTakesAnother(p.Provider) },
						Then: func(cx *core.Scope) core.Node {
							id := providerID.GetUntracked()
							return agentAccountForm(cx, app, id, busy, opened, report, func(provider string) {
								if providerID.GetUntracked() != id {
									return
								}
								reset()
								providerID.Set(provider)
							})
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							core.Show{
								When: func() bool { p := entry(); return inventory() && p != nil && p.InstallCommand != "" },
								Then: func(cx *core.Scope) core.Node {
									return actionButton("provider-detail-install-btn", lucide.Download, func() string { return locales.ProviderInstallRun(cx) }, func() {
										id := providerID.GetUntracked()
										close()
										actions.install(id)
									})
								},
							},
							core.Show{
								When: func() bool { return inventory() && !needsNoProgram() },
								Then: func(cx *core.Scope) core.Node {
									return actionButton("provider-detail-binary-btn", lucide.Settings, func() string { return locales.ProviderCustomBinary(cx) }, func() {
										id := providerID.GetUntracked()
										close()
										actions.editBinary(id)
									})
								},
							},
							actionButton("provider-refresh-btn", lucide.RefreshCw, func() string { return locales.ProviderRefresh(cx) }, func() {
								id := providerID.GetUntracked()
								still := begin("refresh")
								app.RefreshProviderCatalog(id, func(err error) {
									if !still() {
										return
									}
									busy.Set("")
									if err != nil {
										report(refusedText(cx, app, id, err))
									}
								})
							}),
							core.Show{
								When: func() bool { return !needsNoProgram() },
								Then: func(cx *core.Scope) core.Node {
									return actionButton("provider-check-update-btn", lucide.Download, func() string { return locales.ProviderCheckUpdate(cx) }, func() {
										id := providerID.GetUntracked()
										still := begin("check")
										app.CheckProviderUpdate(id, func(c protocol.ProviderUpdateCheck, err error) {
											if !still() {
												return
											}
											busy.Set("")
											if err != nil {
												report(app.UserError(err))
												return
											}
											check.Set(&c)
										})
									})
								},
							},
							actionButton("provider-diagnostic-btn", lucide.Stethoscope, func() string { return locales.ProviderDiagnostic(cx) }, func() {
								id := providerID.GetUntracked()
								still := begin("diagnostic")
								app.LoadProviderDiagnostic(id, func(d protocol.ProviderDiagnostic, err error) {
									if !still() {
										return
									}
									busy.Set("")
									if err != nil {
										report(app.UserError(err))
										return
									}
									diagnostic.Set(d.Text)
								})
							}),
							core.Show{
								When: func() bool { p := entry(); return p != nil && p.Source == "custom" },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "provider-remove-btn",
										Icon:     lucide.Trash,
										TextFunc: func() string { return locales.ProviderRemove(cx) },
										Variant:  ui.ButtonDanger,
										Size:     ui.SizeSmall,
										OnPress: func() {
											id := providerID.GetUntracked()
											close()
											app.RemoveProvider(id)
										},
									}
								},
							},
							core.Show{
								When: func() bool { return busy.Get() != "" },
								Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 14} },
							},
						},
					},
					core.Show{
						When: func() bool { return failure.Get() != "" || entry() != nil && entry().CatalogError != "" },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string {
								if s := failure.Get(); s != "" {
									return s
								}
								if p := entry(); p != nil {
									return catalogRefusal(cx, *p)
								}
								return ""
							}, 12, ui.Regular, colors.Danger)
						},
					},
					core.Show{
						When: func() bool { return success.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(success.Get, 12, ui.Regular, func() core.Color { return theme.StatusSuccess(cx.Dark()) })
						},
					},
					core.Show{
						When: func() bool { return strings.TrimSpace(diagnostic.Get()) != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
										Children: []core.Node{
											theme.Textf(func() string { return locales.ProviderDiagnostic(cx) }, 12, ui.Medium, colors.Muted),
											motion.IconButton{
												TestID:    "provider-diagnostic-copy",
												Icon:      lucide.Copy,
												Size:      24,
												LabelFunc: func() string { return locales.ActionCopy(cx) },
												OnPress:   func() { cx.SetClipboard(diagnostic.GetUntracked()) },
											},
										},
									},
									core.Scroll{
										TestID:    "provider-diagnostic-output",
										Style:     core.Style{MaxHeight: core.Pt(180), FlexShrink: core.NoShrink, Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
										StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
										Children:  []core.Node{core.Text{ContentFunc: diagnostic.Get, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}}},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { p := entry(); return p != nil && (len(models()) > 0 || takesModels(*p)) },
						Then: func(cx *core.Scope) core.Node {
							return motion.FormSection{
								TitleFunc: func() string { return locales.ProviderShownModels(cx) },
								Children: []core.Node{
									core.Scroll{
										// The form above it is as high as the dialog, which scrolls: the list would give way down to half a row.
										Style: core.Style{MaxHeight: core.Pt(240), FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Each(models, func(m protocol.AgentModelDefinition) string { return m.ID },
												func(cx *core.Scope, item func() protocol.AgentModelDefinition, _ func() int) core.Node {
													return motion.FormRow{
														TitleFunc: func() string { return item().Label },
														DetailFunc: func() string {
															// Every bot has one model, always under the same ID.
															if isNSGoBot() {
																return ""
															}
															if hasFacts() {
																return modelFactsText(cx, item())
															}
															return item().ID
														},
														Below: core.Show{
															When: func() bool { return hasFacts() && facts.model.Get() == item().ID },
															Then: func(cx *core.Scope) core.Node {
																return modelFactsForm(cx, app, providerID.GetUntracked(), core.Untracked(cx, item), facts)
															},
														},
														Control: core.View{
															Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
															Children: []core.Node{
																core.Show{When: hasFacts, Then: func(cx *core.Scope) core.Node {
																	return modelFactsButton(cx, app, providerID.GetUntracked(), facts, item)
																}},
																core.Show{
																	When: func() bool { return app.DaemonConfig.Get().Providers[providerID.Get()].HasAddedModel(item().ID) },
																	Then: func(cx *core.Scope) core.Node {
																		return motion.IconButton{
																			TestID:    "provider-model-remove-" + item().ID,
																			Icon:      lucide.Trash,
																			Size:      24,
																			LabelFunc: func() string { return locales.ProviderModelRemove(cx, item().Label) },
																			OnPress: func() {
																				id := item().ID
																				app.SaveProviderConf(providerID.GetUntracked(), func(c *protocol.ProviderUserConf) { c.RemoveModel(id) })
																			},
																		}
																	},
																},
																motion.Checkbox{
																	TestID:    "provider-model-" + item().ID,
																	LabelFunc: func() string { return item().Label },
																	Checked:   func() bool { return isShown(item().ID) },
																	OnChange:  func(on bool) { toggleShown(item().ID, on) },
																},
															},
														},
													}
												}),
										},
									},
									core.Show{
										When: func() bool { p := entry(); return p != nil && takesModels(*p) },
										Then: func(cx *core.Scope) core.Node { return providerModelForm(cx, app, entry) },
									},
								},
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "provider-detail-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  close,
			},
		},
	}
}

// acpCatalogDialog lists the ACP agent presets and adds one as a provider (Paseo packages/app/src/data/acp-provider-catalog.ts). setUp opens the settings of an added provider that cannot run without them.
func acpCatalogDialog(cx *core.Scope, app *state.AppState, open *core.Signal[bool], setUp func(id string)) core.Node {
	colors := ui.ColorsOf(cx)
	entries := core.NewSignalFunc(cx, []protocol.ACPCatalogEntry(nil), nil)
	filter := core.NewSignal(cx, "")
	adding := core.NewSignal(cx, "")
	load := func() {
		app.LoadACPCatalog(func(list []protocol.ACPCatalogEntry, err error) {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			entries.Set(list)
		})
	}
	cx.Effect(func() {
		if open.Get() {
			cx.Untrack(load)
		}
	})
	visible := func() []protocol.ACPCatalogEntry {
		q := strings.ToLower(strings.TrimSpace(filter.Get()))
		var out []protocol.ACPCatalogEntry
		for _, e := range entries.Get() {
			if q == "" || strings.Contains(strings.ToLower(e.Title+" "+e.ID+" "+e.Description), q) {
				out = append(out, e)
			}
		}
		return out
	}
	return motion.Dialog{
		TestID: "acp-catalog-dialog",
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(560, w-40))}
			}
			return core.Style{}
		},
		Open:      open.Get,
		TitleFunc: func() string { return locales.AcpCatalogTitle(cx) },
		OnOpenChange: func(o bool, _ base.Reason) {
			open.Set(o)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					motion.Input{
						TestID:          "acp-catalog-filter",
						Value:           filter.Get,
						OnChange:        filter.Set,
						PlaceholderFunc: func() string { return locales.AcpCatalogFilter(cx) },
						LabelFunc:       func() string { return locales.AcpCatalogFilter(cx) },
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(420)},
						Children: []core.Node{
							motion.FormSection{
								Children: []core.Node{
									core.Each(visible, func(e protocol.ACPCatalogEntry) string { return e.ID },
										func(cx *core.Scope, item func() protocol.ACPCatalogEntry, _ func() int) core.Node {
											return motion.FormRow{
												TitleFunc:  func() string { return item().Title },
												DetailFunc: func() string { return item().Description },
												Below: core.Show{
													When: func() bool { return len(item().Command) > 0 },
													Then: func(cx *core.Scope) core.Node {
														return core.Text{
															ContentFunc: func() string { return strings.Join(item().Command, " ") },
															MaxLines:    1,
															Style:       core.Style{FontFamily: ui.Mono, FontSize: 11},
															StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
														}
													},
												},
												Control: motion.Action{
													TestID: "acp-catalog-add-" + item().ID,
													TextFunc: func() string {
														if item().Added {
															return locales.AcpCatalogAdded(cx)
														}
														return locales.AcpCatalogAdd(cx)
													},
													Variant:  ui.ButtonOutline,
													Size:     ui.SizeSmall,
													Disabled: func() bool { return item().Added || adding.Get() != "" },
													OnPress: func() {
														id, needsSetup := item().ID, item().Extends != ""
														adding.Set(id)
														app.AddACPPreset(id, func(err error) {
															adding.Set("")
															if err != nil {
																app.NotifyError(err.Error())
																return
															}
															if needsSetup {
																open.Set(false)
																setUp(id)
																return
															}
															load()
														})
													},
												},
											}
										}),
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "acp-catalog-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  func() { open.Set(false) },
			},
		},
	}
}
