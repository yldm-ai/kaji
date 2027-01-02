package screens

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/mcpview"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/secretsview"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// followDraft puts next, which was just loaded, into draft, unless draft holds an edit of the same thing. loaded is what it was loaded with before.
func followDraft[T comparable](draft *core.Signal[T], loaded *T, next T, same bool) {
	if !same || draft.GetUntracked() == *loaded {
		draft.Set(next)
	}
	*loaded = next
}

// ProjectsScreen keeps the field radio's back stack separate from the archive on the host.
func ProjectsScreen(cx *core.Scope, app *state.AppState, editOnOpen bool) core.Node {
	colors := ui.ColorsOf(cx)
	setupDraft := core.NewSignal(cx, "")
	sharedDraft := core.NewSignal(cx, "")
	nameDraft := core.NewSignal(cx, "")
	cleanupModeDraft := core.NewSignal(cx, protocol.ProjectCleanupInherit)
	cleanupRulesDraft := core.NewSignal(cx, protocol.WorkspaceCleanupRules{})
	shipModeDraft := core.NewSignal(cx, protocol.ShipBranchPR)
	shipPromptDraft := core.NewSignal(cx, "")
	agentDraft := core.NewSignal(cx, protocol.ProjectAgent{})
	openAddProject := func(tab string) {
		app.Shell.AddProjectTab.Set(tab)
		app.Shell.AddProjectOpen.Set(true)
	}

	selectedProj := core.NewMemoFunc(cx, func() *protocol.Project {
		id := app.SelectedProjID.Get()
		list := app.Projects.Get()
		for i := range list {
			if list[i].ID == id {
				cp := list[i]
				return &cp
			}
		}
		if len(list) > 0 {
			cp := list[0]
			return &cp
		}
		return nil
	}, func(a, b *protocol.Project) bool {
		if a == b {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		return state.EqualProject(*a, *b)
	})

	isCompact := core.NewMemo(cx, func() bool { return Pages.Use(cx) != nil })
	// On a phone the projects are a list and a project's details open in its place (state.ShellUIState.DetailOpen), with back to the list.
	detailOpen := app.Shell.DetailOpen
	editing := core.NewSignal(cx, editOnOpen)

	// The projects are read again whenever the app refreshes, which must not take what is being changed.
	var loaded struct {
		id, name, setup, shared, shipPrompt string
		shipMode                            protocol.ShipMode
		cleanupMode                         protocol.ProjectCleanupMode
		cleanupRules                        protocol.WorkspaceCleanupRules
		agent                               protocol.ProjectAgent
	}
	cx.Effect(func() {
		p := selectedProj.Get()
		cx.Untrack(func() {
			if p != nil && loaded.id != "" && p.ID != loaded.id && loaded.id == app.SelectedProjID.GetUntracked() {
				// The chosen project is gone, and its details would show the first one instead.
				editing.Set(false)
				if isCompact.GetUntracked() {
					detailOpen.Set(false)
				}
			}
			if p != nil {
				same := p.ID == loaded.id
				loaded.id = p.ID
				followDraft(nameDraft, &loaded.name, p.Name, same)
				followDraft(setupDraft, &loaded.setup, p.WorktreeSetup, same)
				followDraft(sharedDraft, &loaded.shared, shellkit.SharedPathsText(p.SharedPaths), same)
				cleanupMode := protocol.ProjectCleanupInherit
				if p.Cleanup != nil && p.Cleanup.Mode != "" {
					cleanupMode = p.Cleanup.Mode
				}
				followDraft(cleanupModeDraft, &loaded.cleanupMode, cleanupMode, same)
				followDraft(cleanupRulesDraft, &loaded.cleanupRules, app.CleanupRulesFor(*p), same)
				followDraft(shipModeDraft, &loaded.shipMode, cmp.Or(p.ShipMode, protocol.ShipBranchPR), same)
				followDraft(shipPromptDraft, &loaded.shipPrompt, p.ShipPrompt, same)
				followDraft(agentDraft, &loaded.agent, p.Agent, same)
			}
		})
	})

	listLevel := func() bool { return !isCompact.Get() || !detailOpen.Get() }
	removing, removeOpen := core.NewSignalFunc(cx, protocol.Project{}, nil), core.NewSignal(cx, false)
	detailShown := func() bool {
		if isCompact.Get() {
			return detailOpen.Get()
		}
		return editing.Get()
	}

	return core.View{
		TestID: "screen-projects",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			if app.ProjectsTab.Get() == state.ProjectsTabList {
				app.SelectedProjID.Get()
				if isCompact.Get() {
					detailOpen.Get()
				}
			}
		})},
		Children: []core.Node{
			projectRemoveDialog(cx, app, removing.Get, removeOpen),
			ScreenHeader(cx, app, lucide.BookOpen, func() string {
				if p := selectedProj.Get(); p != nil && !listLevel() {
					return p.Name
				}
				return locales.ProjectsTitle(cx)
			},
				core.View{
					StyleFunc: func() core.Style {
						if !listLevel() {
							return core.Style{Display: core.DisplayNone}
						}
						return core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, MinWidth: core.Pt(0)}
					},
					Children: []core.Node{
						// A phone's header has room for one ＋, which offers both ways to add a project.
						core.Show{When: isCompact.Get, Then: func(cx *core.Scope) core.Node {
							return Pages.Use(cx).AddProject(cx, openAddProject)
						}},
						core.Show{When: func() bool { return !isCompact.Get() }, Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
								motion.Action{
									TestID:   "projects-clone-toggle",
									TextFunc: func() string { return locales.ProjectsCloneGitHub(cx) },
									Icon:     lucide.GitBranch,
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { openAddProject(state.AddProjectClone) },
								},
								motion.Action{
									TestID:   "projects-add-btn",
									TextFunc: func() string { return locales.ProjectsAdd(cx) },
									Icon:     lucide.Plus,
									Variant:  ui.ButtonSecondary,
									Size:     ui.SizeSmall,
									OnPress:  func() { openAddProject(state.AddProjectFolder) },
								},
							}}
						}},
					},
				}),
			core.Show{When: listLevel, Then: func(cx *core.Scope) core.Node {
				return screenTabs(cx, "projects-tabs", func() []ui.Option[string] {
					return []ui.Option[string]{
						{Value: state.ProjectsTabList, Icon: lucide.BookOpen, Label: locales.NavProjects(cx), TestID: "projects-tab-projects"},
						{Value: state.ProjectsTabCleanup, Icon: lucide.BrushCleaning, Label: locales.FleetViewCleanup(cx), TestID: "projects-tab-cleanup"},
						{Value: state.ProjectsTabArchived, Icon: lucide.ClockFading, Label: locales.SidebarArchived(cx), TestID: "projects-tab-archived"},
					}
				}, app.ProjectsTab, nil)
			}},
			core.Show{
				When: func() bool { return app.ProjectsTab.Get() == state.ProjectsTabCleanup },
				Then: func(cx *core.Scope) core.Node { return projectsCleanup(cx, app) },
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return app.ProjectsTab.Get() == state.ProjectsTabArchived },
						Then: func(cx *core.Scope) core.Node { return projectsArchived(cx, app) },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(app.Projects.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.Scroll{
										Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
												Children: []core.Node{
													core.View{
														Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(640), Gap: 16},
														Children: []core.Node{
															centeredEmpty(cx, "archive", func() string { return locales.ProjectsEmpty(cx) },
																motion.Action{
																	TestID:   "projects-empty-add",
																	TextFunc: func() string { return locales.ProjectsAdd(cx) },
																	Variant:  ui.ButtonGhost,
																	OnPress:  func() { openAddProject(state.AddProjectFolder) },
																}),
															// Folders the user already ran sessions in (Paseo project-suggestions in the projects empty state).
															motion.FormSection{
																TitleFunc: func() string { return locales.ShellSuggested(cx) },
																Children: []core.Node{
																	core.View{Style: core.Style{Padding: core.All(10)}, Children: []core.Node{shellkit.SuggestionList(cx, app, nil)}},
																},
															},
														},
													},
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
										Children: []core.Node{
											core.Show{When: func() bool { return !detailShown() && isCompact.Get() }, Then: func(cx *core.Scope) core.Node {
												return Pages.Use(cx).Projects(cx, app)
											}},
											core.Show{When: func() bool { return !detailShown() && !isCompact.Get() }, Then: func(cx *core.Scope) core.Node {
												singleProject := core.NewMemo(cx, func() bool { return len(app.Projects.Get()) == 1 }).Get
												fewProjects := core.NewMemo(cx, func() bool { return len(app.Projects.Get()) <= 3 }).Get
												return core.Scroll{TestID: "archive-shelf", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
													core.View{Style: core.Style{Direction: core.Row, Gap: 18, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Padding: core.All(20)}, StyleFunc: func() core.Style {
														if fewProjects() {
															return core.Style{MinHeight: core.Pt(min(650, cx.Env().Window().Height*.65)), AlignItems: core.AlignCenter, AlignContent: core.AlignCenter}
														}
														return core.Style{}
													}, Children: []core.Node{
														core.EachFunc(app.Projects.Get, func(p protocol.Project) string { return p.ID }, state.EqualProject, func(cx *core.Scope, item func() protocol.Project, _ func() int) core.Node {
															selected := func() bool { return app.SelectedProjID.Get() == item().ID }
															return motion.Button{TestID: "projects-row-" + item().ID, LabelFunc: func() string { return item().Name }, Selected: selected, OnPress: func(core.PressEvent) {
																app.SelectedProjID.Set(item().ID)
																editing.Set(true)
															}, StyleFunc: func() core.Style {
																if singleProject() {
																	return core.Style{Width: core.Pt(380)}
																}
																return core.Style{}
															}, Style: core.Style{Width: core.Pt(238), MaxWidth: core.Pct(100), AlignItems: core.AlignCenter, Gap: 6, Padding: core.All(10), CornerRadius: 24, Hover: &core.Style{Background: core.RGBA(0x55ebcf, .13)}}, Children: []core.Node{
																core.Show{When: singleProject, Then: func(cx *core.Scope) core.Node { return motion.Dial(cx, "archive") }, Else: func(*core.Scope) core.Node { return motion.Miniature("archive", 218, 155) }},
																core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
																	motion.Crest(lucide.BookOpen, 34, selected),
																	core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 2, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 16, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
																}},
															}}
														}),
													}},
												}}
											}},
											core.Show{When: func() bool { return !isCompact.Get() && editing.Get() }, Then: func(cx *core.Scope) core.Node {
												return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{
													motion.Action{TestID: "archive-return", Icon: lucide.ChevronLeft, TextFunc: func() string { return locales.NavProjects(cx) }, Variant: ui.ButtonOutline, OnPress: func() { editing.Set(false) }},
												}}
											}},
											// The selected volume uses the full reading area.
											core.Show{When: detailShown, Then: func(cx *core.Scope) core.Node {
												return core.Scroll{
													Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
													Children: []core.Node{
														core.View{
															Style:     core.Style{AlignItems: core.AlignCenter},
															StyleFunc: compactPadding(cx, isCompact, core.All(24)),
															Children: []core.Node{
																core.View{
																	Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
																	Children: []core.Node{
																		motion.FormSection{
																			TitleFunc: func() string { return locales.ProjectsTitle(cx) },
																			Children: []core.Node{
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsName(cx) },
																					Control: core.View{
																						StyleFunc: fieldWidth(cx, 260),
																						Children: []core.Node{
																							motion.Input{Value: nameDraft.Get, OnChange: nameDraft.Set, LabelFunc: func() string { return locales.ProjectsName(cx) }},
																						},
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsPath(cx) },
																					DetailFunc: func() string {
																						if p := selectedProj.Get(); p != nil {
																							return p.Path
																						}
																						return ""
																					},
																				},
																				projectAgentRow(app, agentDraft),
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsWorktreeSetup(cx) },
																					Control: core.View{
																						StyleFunc: fieldWidth(cx, 260),
																						Children: []core.Node{
																							motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "projects-setup", Value: setupDraft.Get, OnChange: setupDraft.Set, PlaceholderFunc: func() string { return locales.ProjectsWorktreeSetupPlaceholder(cx) }, LabelFunc: func() string { return locales.ProjectsWorktreeSetup(cx) }},
																							setupSuggestion(cx, app, selectedProj.Get, setupDraft),
																						},
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsSharedPaths(cx) },
																					Control: core.View{
																						StyleFunc: fieldWidth(cx, 260),
																						Children: []core.Node{
																							motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "projects-shared-paths", Value: sharedDraft.Get, OnChange: sharedDraft.Set, Placeholder: "node_modules, .venv", LabelFunc: func() string { return locales.ProjectsSharedPaths(cx) }},
																						},
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsCleanup(cx) },
																					Control: motion.Select[protocol.ProjectCleanupMode]{
																						TestID:   "projects-cleanup-mode",
																						Value:    cleanupModeDraft.Get,
																						OnChange: cleanupModeDraft.Set,
																						Options: []ui.Option[protocol.ProjectCleanupMode]{
																							{Value: protocol.ProjectCleanupInherit, Label: locales.ProjectsCleanupInherit(cx)},
																							{Value: protocol.ProjectCleanupOff, Label: locales.ProjectsCleanupOff(cx)},
																							{Value: protocol.ProjectCleanupCustom, Label: locales.ProjectsCleanupCustom(cx)},
																						},
																					},
																				},
																				motion.Reveal{
																					When: func() bool { return cleanupModeDraft.Get() == protocol.ProjectCleanupCustom },
																					Then: func(cx *core.Scope) core.Node {
																						return core.Group(workspaceCleanupRuleRows(cx, "projects-cleanup", cleanupRulesDraft.Get, cleanupRulesDraft.Set, func(_ string, row core.Node) core.Node { return row }))
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsShipMode(cx) },
																					Control: motion.Select[protocol.ShipMode]{
																						TestID:   "projects-ship-mode",
																						Value:    shipModeDraft.Get,
																						OnChange: shipModeDraft.Set,
																						Options: []ui.Option[protocol.ShipMode]{
																							{Value: protocol.ShipBranchPR, Label: locales.ProjectsShipBranchPR(cx)},
																							{Value: protocol.ShipTrunk, Label: locales.ProjectsShipTrunk(cx)},
																							{Value: protocol.ShipCustom, Label: locales.ProjectsShipCustom(cx)},
																						},
																					},
																				},
																				motion.Reveal{
																					When: func() bool { return shipModeDraft.Get() == protocol.ShipCustom },
																					Then: func(cx *core.Scope) core.Node {
																						return motion.FormRow{
																							TitleFunc: func() string { return locales.ProjectsShipPrompt(cx) },
																							Control: core.View{
																								StyleFunc: fieldWidth(cx, 260),
																								Children: []core.Node{
																									motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "projects-ship-prompt", Value: shipPromptDraft.Get, OnChange: shipPromptDraft.Set, Placeholder: "ship-staging", LabelFunc: func() string { return locales.ProjectsShipPrompt(cx) }},
																								},
																							},
																						}
																					},
																				},
																			},
																		},
																		core.View{
																			Style: core.Style{Direction: core.Row, Gap: 8},
																			StyleFunc: func() core.Style {
																				if isCompact.Get() {
																					return core.Style{Wrap: core.Wrap}
																				}
																				return core.Style{}
																			},
																			Children: []core.Node{
																				motion.Action{
																					TestID:   "projects-save",
																					TextFunc: func() string { return locales.ActionSave(cx) },
																					Variant:  ui.ButtonPrimary,
																					OnPress: func() {
																						p := selectedProj.GetUntracked()
																						cl := app.Client()
																						if p == nil {
																							return
																						}
																						if cl == nil {
																							app.NotifyError(locales.DaemonNotConnected(cx))
																							return
																						}
																						updated := *p
																						// A project without a name could not be told from the others.
																						updated.Name = cmp.Or(strings.TrimSpace(nameDraft.GetUntracked()), p.Name)
																						nameDraft.Set(updated.Name)
																						// The fields show what is saved, else they would hold an edit for good and hide what another client changes.
																						updated.WorktreeSetup = strings.TrimSpace(setupDraft.GetUntracked())
																						setupDraft.Set(updated.WorktreeSetup)
																						updated.SharedPaths = shellkit.ParseSharedPaths(sharedDraft.GetUntracked())
																						sharedDraft.Set(shellkit.SharedPathsText(updated.SharedPaths))
																						updated.Agent = agentDraft.GetUntracked()
																						updated.ShipMode = shipModeDraft.GetUntracked()
																						updated.ShipPrompt = ""
																						if updated.ShipMode == protocol.ShipCustom {
																							updated.ShipPrompt = strings.TrimSpace(shipPromptDraft.GetUntracked())
																							shipPromptDraft.Set(updated.ShipPrompt)
																						}
																						switch mode := cleanupModeDraft.GetUntracked(); mode {
																						case protocol.ProjectCleanupInherit:
																							updated.Cleanup = nil
																						case protocol.ProjectCleanupCustom:
																							rules := cleanupRulesDraft.GetUntracked()
																							updated.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: mode, Rules: &rules}
																						default:
																							updated.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: mode}
																						}
																						go func() {
																							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																							defer cancel()
																							if _, err := cl.UpdateProject(ctx, updated); err != nil {
																								app.Scope.Post(func() { app.NotifyError(err.Error()) })
																								return
																							}
																							app.Scope.Post(func() { app.NotifyInfo(locales.ProjectsSaved(cx)) })
																							app.RefreshAll()
																						}()
																					},
																				},
																				motion.Action{
																					TextFunc: func() string { return locales.NewWorkspace(cx) },
																					Variant:  ui.ButtonSecondary,
																					OnPress: func() {
																						if p := selectedProj.GetUntracked(); p != nil {
																							app.CreateWorkspace(protocol.CreateWorkspaceRequest{
																								ProjectID:      p.ID,
																								Cwd:            p.Path,
																								CreateWorktree: p.IsGitRepo,
																							})
																						}
																					},
																				},
																				motion.Action{
																					TextFunc: func() string { return locales.ProjectsRemove(cx) },
																					Variant:  ui.ButtonOutline,
																					OnPress: func() {
																						if p := selectedProj.GetUntracked(); p != nil {
																							removing.Set(*p)
																							removeOpen.Set(true)
																						}
																					},
																				},
																			},
																		},
																		mcpview.Section(cx, app, mcpview.Options{
																			TestID: "projects-mcp",
																			Title:  func() string { return locales.McpTitle(cx) },
																			Scope:  protocol.SecretScopeProject,
																			ScopeID: func() string {
																				if p := selectedProj.Get(); p != nil {
																					return p.ID
																				}
																				return ""
																			},
																			Footer: func() string { return locales.McpProjectSubtitle(cx) },
																		}),
																		secretsview.Section(cx, app, secretsview.Options{
																			TestID: "projects-secrets",
																			Scope:  protocol.SecretScopeProject,
																			ScopeID: func() string {
																				if p := selectedProj.Get(); p != nil {
																					return p.ID
																				}
																				return ""
																			},
																		}),
																	},
																},
															},
														},
													},
												}
											}},
										},
									}
								},
							}
						},
					}
				},
			},
		},
	}
}

// projectRemoveDialog asks before project is removed, because its secrets and MCP servers cannot be brought back.
func projectRemoveDialog(cx *core.Scope, app *state.AppState, project func() protocol.Project, open *core.Signal[bool]) core.Node {
	return motion.AlertDialog{
		TestID:          "project-remove-dialog",
		Open:            open.Get,
		TitleFunc:       func() string { return locales.ProjectsRemoveTitle(cx, project().Name) },
		DescriptionFunc: func() string { return locales.ProjectsRemoveDetail(cx) },
		OnOpenChange:    func(o bool, _ base.Reason) { open.Set(o) },
		Actions: []ui.AlertAction{
			{TestID: "project-remove-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { open.Set(false) }},
			{
				TestID:   "project-remove-confirm",
				TextFunc: func() string { return locales.ProjectsRemove(cx) },
				Role:     core.AlertDestructive,
				OnPress: func() {
					open.Set(false)
					cl, id := app.Client(), core.Untracked(cx, project).ID
					if cl == nil {
						app.NotifyError(locales.DaemonNotConnected(cx))
						return
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						if err := cl.RemoveProject(ctx, id); err != nil {
							app.Scope.Post(func() { app.NotifyError(err.Error()) })
							return
						}
						app.RefreshAll()
					}()
				},
			},
		},
	}
}
