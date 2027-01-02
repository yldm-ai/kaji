package modals

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBotDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	handleVal := core.NewSignal(cx, "")
	purposeVal := core.NewSignal(cx, "")
	providerVal := core.NewSignal(cx, "")
	// Empty until somebody picks a mode, so that the host knows a choice from what the dialog began with.
	permVal := core.NewSignal(cx, "")
	catFilter := core.NewSignal(cx, "all")
	importDir := core.NewSignal(cx, "")
	importReply := core.NewSignal(cx, "")

	cx.Effect(func() {
		if app.Bots.NewBotOpen.Get() {
			cx.Untrack(func() {
				cfg := app.DaemonConfig.GetUntracked()
				permVal.Set("")
				defProv := strings.TrimSpace(cfg.DefaultProvider)
				all := app.Providers.GetUntracked()
				// A default this computer does not offer is no choice of the list.
				if !slices.ContainsFunc(all, func(p protocol.ProviderSnapshotEntry) bool { return p.Enabled && p.Provider == defProv }) {
					if i := slices.IndexFunc(all, func(p protocol.ProviderSnapshotEntry) bool {
						return p.Enabled && p.Status == protocol.ProviderStatusReady
					}); i >= 0 {
						defProv = all[i].Provider
					}
				}
				providerVal.Set(defProv)
			})
		}
	})

	filteredTemplates := core.NewMemoFunc(cx, func() []protocol.BotTemplate {
		cat := catFilter.Get()
		all := app.Bots.Templates.Get()
		if cat == "" || cat == "all" {
			return all
		}
		var out []protocol.BotTemplate
		for _, t := range all {
			if strings.EqualFold(t.Category, cat) {
				out = append(out, t)
			}
		}
		return out
	}, nil)

	tabBtn := func(id string, labelFn func() string) core.Node {
		active := func() bool { return app.Bots.NewBotTab.Get() == id }
		return motion.Button{
			TestID:    "new-bot-tab-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { app.Bots.NewBotTab.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}},
			},
		}
	}

	catBtn := func(id string, labelFn func() string) core.Node {
		active := func() bool { return catFilter.Get() == id }
		return motion.Button{
			TestID:    "bot-template-cat-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { catFilter.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 12, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Accent(), BorderColor: colors.Accent(), Color: colors.OnAccent()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12}},
			},
		}
	}

	providers := func() []ui.Option[string] {
		var opts []ui.Option[string]
		for _, p := range app.Providers.Get() {
			if !p.Enabled {
				continue
			}
			lbl := p.Label
			if lbl == "" {
				lbl = p.Provider
			}
			opts = append(opts, ui.Option[string]{Value: p.Provider, Label: lbl})
		}
		return opts
	}
	permission := func() string {
		if v := permVal.Get(); v != "" {
			return v
		}
		if mode := app.DaemonConfig.Get().Bots.DefaultPermissionMode; mode != "" {
			return string(mode)
		}
		chosen := providerVal.Get()
		all := app.Providers.Get()
		i := slices.IndexFunc(all, func(p protocol.ProviderSnapshotEntry) bool { return p.Provider == chosen })
		if i < 0 {
			return string(protocol.BotPermFull)
		}
		return string(protocol.BotPermissionFor(all[i].DefaultModeID))
	}
	permissions := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
			{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
			{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
			{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
		}
	}
	useTemplate := func(cur protocol.BotTemplate) {
		name, line, _ := formdata.LocalizedTemplateText(cx, cur)
		app.Bots.CreateBot(protocol.BotCreateRequest{
			TemplateID:     cur.ID,
			Name:           name,
			Purpose:        line,
			Provider:       strings.TrimSpace(providerVal.GetUntracked()),
			PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()), PermissionModeChosen: permVal.GetUntracked() != "",
		}, nil)
	}
	create := func() {
		name := strings.TrimSpace(nameVal.GetUntracked())
		if name == "" {
			return
		}
		app.Bots.CreateBot(protocol.BotCreateRequest{
			Name:           name,
			Handle:         strings.TrimSpace(handleVal.GetUntracked()),
			Purpose:        strings.TrimSpace(purposeVal.GetUntracked()),
			Provider:       strings.TrimSpace(providerVal.GetUntracked()),
			PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()), PermissionModeChosen: permVal.GetUntracked() != "",
		}, func(protocol.Bot) {
			nameVal.Set("")
			handleVal.Set("")
			purposeVal.Set("")
		})
	}
	// A plan is about the folder and the reply it was made from, so a change of either asks for a new one.
	setImport := func(value *core.Signal[string]) func(string) {
		return func(v string) {
			value.Set(v)
			app.Bots.ImportPlan.Set(nil)
		}
	}
	scanImport := func() { app.Bots.ScanImport(importDir.GetUntracked(), importReply.GetUntracked()) }
	applyImport := func() {
		// Read the plan at press time: a re-scan replaces it while this preview stays mounted.
		plan := app.Bots.ImportPlan.GetUntracked()
		if plan == nil {
			return
		}
		app.Bots.ApplyImport(protocol.BotImportApplyRequest{
			SourceDir:   plan.SourceDir,
			PastedReply: importReply.GetUntracked(),
			Provider:    strings.TrimSpace(providerVal.GetUntracked()),
		})
	}

	if s := sheetViews.Use(cx); s != nil {
		return s.NewBot(cx, app, formdata.NewBotForm{
			Name: nameVal, Handle: handleVal, Purpose: purposeVal, Provider: providerVal,
			Permission: permission, SetPermission: permVal.Set,
			Category: catFilter, ImportDir: importDir, ImportReply: importReply,
			Templates: filteredTemplates.Get, Providers: providers, Permissions: permissions,
			Use: useTemplate, Create: create, Scan: scanImport, Apply: applyImport,
		})
	}
	return motion.Dialog{
		TestID:    "new-bot-dialog",
		Open:      app.Bots.NewBotOpen.Get,
		TitleFunc: func() string { return locales.BotsNewBot(cx) },
		StyleFunc: clampedDesktopDialogStyle(cx, app.Bots.NewBotOpen.Get, 640),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									tabBtn("templates", func() string { return locales.BotsModalTabTemplates(cx) }),
									tabBtn("scratch", func() string { return locales.BotsModalTabScratch(cx) }),
									tabBtn("import", func() string { return locales.BotsModalTabImport(cx) }),
								},
							},
							core.Show{
								When: func() bool { return len(app.Providers.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Select[string]{
										TestID:      "new-bot-provider",
										LabelFunc:   func() string { return locales.ComposerProvider(cx) },
										Value:       providerVal.Get,
										OnChange:    providerVal.Set,
										OptionsFunc: providers,
									}
								},
							},
						},
					},

					// Tab 1: 24 Built-in Templates
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "templates" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
										Children: []core.Node{
											catBtn("all", func() string { return locales.BotsTemplateCatAll(cx) }),
											catBtn("coding", func() string { return locales.BotsTemplateCatCoding(cx) }),
											catBtn("releases", func() string { return locales.BotsTemplateCatReleases(cx) }),
											catBtn("support", func() string { return locales.BotsTemplateCatSupport(cx) }),
											catBtn("planning", func() string { return locales.BotsTemplateCatPlanning(cx) }),
											catBtn("ops", func() string { return locales.BotsTemplateCatOps(cx) }),
										},
									},
									core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(380), Width: core.Pct(100)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 8, Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Edges{Right: 4}},
												Children: []core.Node{
													core.Each(filteredTemplates.Get, func(t protocol.BotTemplate) string { return t.ID },
														func(cx *core.Scope, item func() protocol.BotTemplate, _ func() int) core.Node {
															tpl := item()
															return core.View{
																TestID: "bot-template-card-" + tpl.ID,
																Style: core.Style{
																	Width:        core.Pct(100),
																	MinWidth:     core.Pt(0),
																	Padding:      core.Edges{Top: 10, Right: 12, Bottom: 10, Left: 12},
																	CornerRadius: 10,
																	BorderWidth:  1,
																	Gap:          6,
																},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, JustifyContent: core.JustifySpaceBetween, Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.Text{
																						ContentFunc: func() string {
																							name, _, _ := formdata.LocalizedTemplateText(cx, item())
																							return name
																						},
																						Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
																						StyleFunc: theme.Colored(colors.Text),
																					},
																					core.Text{
																						ContentFunc: func() string {
																							_, line, _ := formdata.LocalizedTemplateText(cx, item())
																							return line
																						},
																						Style:     core.Style{FontSize: 12},
																						StyleFunc: theme.Colored(colors.Muted),
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					motion.Action{
																						TestID:   "bot-template-use-" + tpl.ID,
																						TextFunc: func() string { return locales.BotsTemplateUse(cx) },
																						Variant:  ui.ButtonPrimary,
																						Size:     ui.SizeSmall,
																						Busy:     app.Bots.Busy.Get,
																						OnPress:  func() { useTemplate(item()) },
																					},
																				},
																			},
																		},
																	},
																	core.Text{
																		ContentFunc: func() string {
																			_, _, detail := formdata.LocalizedTemplateText(cx, item())
																			return detail
																		},
																		Style:     core.Style{FontSize: 11.5},
																		StyleFunc: theme.Colored(colors.Faint),
																	},
																},
															}
														}),
												},
											},
										},
									},
								},
							}
						},
					},

					// Tab 2: Start from scratch
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "scratch" },
						Then: func(cx *core.Scope) core.Node {
							fieldLabel := func(fn func() string) core.Node {
								return core.Text{
									ContentFunc: fn,
									Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
									StyleFunc:   theme.Colored(colors.Muted),
								}
							}
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldName(cx) }),
											motion.Input{
												TestID:          "new-bot-name",
												Value:           nameVal.Get,
												OnChange:        nameVal.Set,
												PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
												LabelFunc:       func() string { return locales.BotsFieldName(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldHandle(cx) }),
											motion.Input{
												TestID:          "new-bot-handle",
												Value:           handleVal.Get,
												OnChange:        handleVal.Set,
												PlaceholderFunc: func() string { return locales.BotsHandlePlaceholder(cx) },
												LabelFunc:       func() string { return locales.BotsFieldHandle(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldPurpose(cx) }),
											motion.Input{
												TestID:          "new-bot-purpose",
												Value:           purposeVal.Get,
												OnChange:        purposeVal.Set,
												Multiline:       true,
												PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
												LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
												Style:           core.Style{MinHeight: core.Pt(70)},
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsPermissionMode(cx) }),
											motion.Select[string]{
												TestID:      "new-bot-permission",
												LabelFunc:   func() string { return locales.BotsPermissionMode(cx) },
												Value:       permission,
												OnChange:    permVal.Set,
												OptionsFunc: permissions,
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
										Children: []core.Node{
											motion.Action{
												TextFunc: func() string { return locales.ActionCancel(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.Bots.NewBotOpen.Set(false) },
											},
											motion.Action{
												TestID:   "new-bot-create-submit",
												TextFunc: func() string { return locales.BotsNewBot(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.Busy.Get,
												Disabled: screens.Blank(nameVal),
												OnPress:  create,
											},
										},
									},
								},
							}
						},
					},

					// Tab 3: Safe Import from folder
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "import" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsFieldFolder(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															motion.Input{
																TestID:          "bot-import-dir",
																Value:           importDir.Get,
																OnChange:        setImport(importDir),
																PlaceholderFunc: func() string { return locales.BotsFieldFolder(cx) },
																LabelFunc:       func() string { return locales.BotsFieldFolder(cx) },
															},
														},
													},
													core.View{
														Style: core.Style{FlexShrink: core.NoShrink},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-import-scan-btn",
																TextFunc: func() string { return locales.BotsImportScan(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																Disabled: screens.Blank(importDir),
																OnPress:  scanImport,
															},
														},
													},
												},
											},
										},
									},
									motion.Input{
										TestID:          "bot-import-reply",
										Value:           importReply.Get,
										OnChange:        setImport(importReply),
										Multiline:       true,
										PlaceholderFunc: func() string { return locales.BotsImportReplyPlaceholder(cx) },
										Style:           core.Style{MinHeight: core.Pt(64)},
									},
									core.Show{
										When: func() bool { return app.Bots.ImportPlan.Get() != nil },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "bot-import-preview",
												Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															p := app.Bots.ImportPlan.Get()
															if p == nil {
																return ""
															}
															return fmt.Sprintf("%s (@%s) · %s: %d · %s: %d (%s: %d, %s: %d)",
																p.SuggestedName, p.SuggestedHandle,
																locales.BotsImportComesOver(cx), len(p.ComesOver),
																locales.BotsImportStaysBehind(cx), len(p.StaysBehind),
																locales.BotsImportSkippedSecrets(cx), p.SkippedSecrets,
																locales.BotsImportRedactedLines(cx), p.RedactedLines)
														},
														Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
														StyleFunc: theme.Colored(colors.Text),
													},
													core.View{
														Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-import-apply-btn",
																TextFunc: func() string { return locales.BotsImportApply(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress:  applyImport,
															},
														},
													},
												},
											}
										},
									},
								},
							}
						},
					},
				},
			},
		},
	}
}

func newBotGroupDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	descVal := core.NewSignal(cx, "")
	routingVal := core.NewSignal(cx, string(protocol.BotGroupRoutingLead))
	leadVal := core.NewSignal(cx, "")
	selectedIDs := core.NewSignalFunc(cx, []string(nil), nil)
	// members are the picked bots the computer still has: one deleted since has no row to take the pick back, and the computer refuses a group with it.
	members := func() []string {
		bots := app.Bots.Bots.Get()
		return slices.DeleteFunc(slices.Clone(selectedIDs.Get()), func(id string) bool {
			return !slices.ContainsFunc(bots, func(b protocol.Bot) bool { return b.ID == id })
		})
	}

	toggleMember := func(botID string) {
		cur := append([]string(nil), selectedIDs.GetUntracked()...)
		if idx := slices.Index(cur, botID); idx >= 0 {
			cur = slices.Delete(cur, idx, idx+1)
			if leadVal.GetUntracked() == botID {
				leadVal.Set("")
			}
		} else {
			cur = append(cur, botID)
		}
		selectedIDs.Set(cur)
	}

	leadOptions := func() []ui.Option[string] {
		opts := []ui.Option[string]{{Value: "", Label: locales.BotsGroupLeadAuto(cx)}}
		sel := selectedIDs.Get()
		for _, b := range app.Bots.SortedBots() {
			if slices.Contains(sel, b.ID) {
				opts = append(opts, ui.Option[string]{Value: b.ID, Label: fmt.Sprintf("%s (@%s)", b.Name, b.Handle)})
			}
		}
		return opts
	}

	routings := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: string(protocol.BotGroupRoutingAuto), Label: locales.BotsGroupRoutingAuto(cx)},
			{Value: string(protocol.BotGroupRoutingLead), Label: locales.BotsGroupRoutingLead(cx)},
			{Value: string(protocol.BotGroupRoutingAll), Label: locales.BotsGroupRoutingAll(cx)},
			{Value: string(protocol.BotGroupRoutingMentionOnly), Label: locales.BotsGroupRoutingMentionOnly(cx)},
		}
	}
	// leads is whether one of the members can be named to answer first.
	leads := func() bool {
		return routingVal.Get() == string(protocol.BotGroupRoutingLead) && len(members()) > 0
	}
	create := func() {
		name := strings.TrimSpace(nameVal.GetUntracked())
		if name == "" || app.Bots.Busy.GetUntracked() {
			return
		}
		ids, lead := core.Untracked(cx, members), leadVal.GetUntracked()
		if !slices.Contains(ids, lead) {
			lead = ""
		}
		app.Bots.CreateGroup(protocol.BotGroup{
			Name:         name,
			Description:  strings.TrimSpace(descVal.GetUntracked()),
			MemberBotIDs: ids,
			RoutingMode:  protocol.BotGroupRoutingMode(routingVal.GetUntracked()),
			LeadBotID:    lead,
		}, func() {
			nameVal.Set("")
			descVal.Set("")
			routingVal.Set(string(protocol.BotGroupRoutingLead))
			leadVal.Set("")
			selectedIDs.Set(nil)
		})
	}

	if s := sheetViews.Use(cx); s != nil {
		return s.NewBotGroup(cx, app, formdata.NewBotGroupForm{
			Name: nameVal, Purpose: descVal, Routing: routingVal, Lead: leadVal, Members: members,
			Toggle: toggleMember, Routings: routings, LeadOptions: leadOptions, Leads: leads, Create: create,
		})
	}
	return motion.Dialog{
		TestID:    "new-bot-group-dialog",
		Open:      app.Bots.NewBotGroupOpen.Get,
		TitleFunc: func() string { return locales.BotsGroupCreateTitle(cx) },
		StyleFunc: clampedDesktopDialogStyle(cx, app.Bots.NewBotGroupOpen.Get, 520),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotGroupOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsFieldName(cx) },
								Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
								StyleFunc:   theme.Colored(colors.Muted),
							},
							motion.Input{
								TestID:          "new-bot-group-name",
								Value:           nameVal.Get,
								OnChange:        nameVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
								LabelFunc:       func() string { return locales.BotsFieldName(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsFieldPurpose(cx) },
								Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
								StyleFunc:   theme.Colored(colors.Muted),
							},
							motion.Input{
								TestID:          "new-bot-group-desc",
								Value:           descVal.Get,
								OnChange:        descVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
								LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(180)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsGroupRoutingLabel(cx) },
										Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
										StyleFunc:   theme.Colored(colors.Muted),
									},
									motion.Select[string]{
										TestID:      "new-bot-group-routing",
										LabelFunc:   func() string { return locales.BotsGroupRoutingLabel(cx) },
										Value:       routingVal.Get,
										OptionsFunc: routings,
										OnChange:    routingVal.Set,
									},
								},
							},
							core.Show{
								When: leads,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(180)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupLeadLabel(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											motion.Select[string]{
												TestID:      "new-bot-group-lead",
												LabelFunc:   func() string { return locales.BotsGroupLeadLabel(cx) },
												Value:       leadVal.Get,
												OptionsFunc: leadOptions,
												OnChange:    leadVal.Set,
											},
										},
									}
								},
							},
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.BotsGroupMembers(cx) },
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Muted),
					},
					core.Show{
						When: func() bool { return len(app.Bots.Bots.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsNoBotsYet(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								Style: core.Style{MaxHeight: core.Pt(240), Width: core.Pct(100)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 5},
										Children: []core.Node{
											core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID },
												func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
													b0 := item()
													checked := func() bool { return slices.Contains(selectedIDs.Get(), item().ID) }
													return motion.Button{
														TestID:    "bot-group-member-" + b0.Handle,
														LabelFunc: func() string { return item().Name },
														OnPress:   func(core.PressEvent) { toggleMember(item().ID) },
														Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(7, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
														StyleFunc: func() core.Style {
															if checked() {
																return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
															}
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																		Children: []core.Node{
																			core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}},
																			core.Text{ContentFunc: func() string { return "@" + item().Handle }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Faint)},
																		},
																	},
																	core.Show{
																		When: func() bool { return strings.TrimSpace(item().Purpose) != "" },
																		Then: func(cx *core.Scope) core.Node {
																			return core.Text{
																				ContentFunc: func() string { return item().Purpose },
																				MaxLines:    1,
																				Style:       core.Style{FontSize: 11.5},
																				StyleFunc:   theme.Colored(colors.Faint),
																			}
																		},
																	},
																},
															},
															core.Text{
																ContentFunc: func() string {
																	if checked() {
																		return "✓"
																	}
																	return ""
																},
																Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
															},
														},
													}
												}),
										},
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.NewBotGroupOpen.Set(false) },
							},
							motion.Action{
								TestID:   "new-bot-group-submit",
								TextFunc: func() string { return locales.BotsNewGroup(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Busy:     app.Bots.Busy.Get,
								Disabled: screens.Blank(nameVal),
								OnPress:  create,
							},
						},
					},
				},
			},
		},
	}
}
