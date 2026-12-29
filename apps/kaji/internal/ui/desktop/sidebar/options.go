package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// listOptions is the ⋯ at the end of the search box: how the list is grouped (by status, or by project as the workspace list did), the filter field, the label filter, what the rows show beside their title, the project grouping's own options, and which workspaces it hides by origin (Orca sidebar layout filters).
func listOptions(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return listOptionsMenu(cx, app, filterShown, motion.MenuFace{
		Style: core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6, FlexShrink: core.NoShrink, Margin: core.Edges{Right: 3}},
		StyleFunc: func() core.Style {
			if (!app.Workbench() && sh.GroupingNow() != state.SidebarGroupStatus) || len(sh.HiddenProvenance.Get()) > 0 || app.SelectedLabelID.Get() != "" {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{theme.Icon(lucide.SlidersHorizontal, 15, colors.Muted)},
	})
}

// listOptionsMenu is the options' menu under face, which shows its trigger: the menu owns the trigger's press, so the face is a plain view, as an IconButton would take the press with no handler.
func listOptionsMenu(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool], face core.Node) core.Node {
	sh := app.Shell
	open := core.NewSignal(cx, false)
	byProject := func() bool { return sh.GroupingNow() == state.SidebarGroupProject }
	toggle := func(testID string, label func() string, on func() bool, flip func()) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: label, Checked: on, OnSelect: flip}
	}
	group := func(mode, testID string, label func() string) core.Node {
		return toggle(testID, label, func() bool { return sh.GroupingNow() == mode }, func() {
			setGrouping(app, mode)
		})
	}
	provenance := func(name, testID string, label func() string) core.Node {
		return toggle(testID, label, func() bool { return sh.ProvenanceHidden(name) }, func() { sh.ToggleProvenanceFilter(name) })
	}
	persisted := func(p *core.Persisted[bool]) func() {
		return func() { _ = p.Set(!p.GetUntracked()) }
	}
	var grouping core.Node = core.Group{}
	if !app.Workbench() {
		grouping = core.Group{
			group(state.SidebarGroupStatus, "sidebar-group-status", func() string { return locales.ShellGroupByStatus(cx) }),
			group(state.SidebarGroupProject, "sidebar-group-project", func() string { return locales.ShellGroupByProject(cx) }),
			group(state.SidebarGroupTimeline, "sidebar-group-timeline", func() string { return locales.ShellGroupByTime(cx) }),
			group(state.SidebarGroupTopic, "sidebar-group-topic", func() string { return locales.ShellGroupByTopic(cx) }),
			ui.MenuSeparator{},
		}
	}
	return motion.Menu{
		TestID:       "sidebar-options",
		LabelFunc:    func() string { return locales.ShellSidebarView(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face:         face,
		Children: []core.Node{
			grouping,
			core.Show{When: func() bool { return sh.GroupingNow() == state.SidebarGroupTopic }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Show{When: app.Topics.MaySwitch, Then: func(cx *core.Scope) core.Node {
						return toggle("sidebar-topics-automatic", func() string { return locales.TopicAutomatic(cx) }, app.Topics.On, func() { app.Topics.SetOn(cx, !core.Untracked(cx, app.Topics.On)) })
					}},
					motion.MenuItem{
						TestID:   "sidebar-topics-again",
						TextFunc: func() string { return locales.TopicSortAgain(cx) },
						Icon:     lucide.Sparkles,
						Disabled: func() bool { return !app.Topics.On() || app.Topics.Sorting() },
						OnSelect: func() { app.Topics.Sort(true) },
					},
					ui.MenuSeparator{},
				}
			}},
			toggle("sidebar-show-filter", func() string { return locales.SidebarShowFilter(cx) }, func() bool { return filterShown.Get() || app.SidebarFilter.Get() != "" }, func() {
				if filterShown.GetUntracked() || app.SidebarFilter.GetUntracked() != "" {
					filterShown.Set(false)
					app.SidebarFilter.Set("")
					return
				}
				filterShown.Set(true)
			}),
			motion.Submenu{
				TestID: "sidebar-labels",
				Text:   locales.LabelsTitle(cx),
				Icon:   lucide.Tag,
				Back:   locales.ShellBack(cx),
				Children: []core.Node{
					toggle("sidebar-label-all", func() string { return locales.SidebarAllLabels(cx) }, func() bool { return app.SelectedLabelID.Get() == "" }, func() { app.SelectedLabelID.Set("") }),
					core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID },
						func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
							id := item().ID
							return toggle("sidebar-label-"+id, func() string { return item().Name }, func() bool { return app.SelectedLabelID.Get() == id }, func() { app.SelectedLabelID.Set(id) })
						}),
					ui.MenuSeparator{},
					motion.MenuItem{
						TestID:   "sidebar-manage-labels",
						TextFunc: func() string { return locales.SidebarManageLabels(cx) },
						OnSelect: func() { app.LabelManagerOpen.Set(true) },
					},
				},
			},
			motion.Submenu{
				TestID: "sidebar-display",
				Text:   locales.SidebarDisplay(cx),
				Icon:   lucide.Eye,
				Back:   locales.ShellBack(cx),
				Children: []core.Node{
					toggle("sidebar-show-branch", func() string { return locales.SidebarShowBranch(cx) }, sh.SidebarShowBranch.Get, persisted(sh.SidebarShowBranch)),
					toggle("sidebar-show-source", func() string { return locales.SidebarShowSource(cx) }, sh.SidebarShowSource.Get, persisted(sh.SidebarShowSource)),
				},
			},
			// Grouped by status, the list orders rows by whose move it is and lists archived workspaces under Done, so it has no use for these. By time it still shows either the archived workspaces or the others.
			core.Show{
				When: func() bool { return sh.GroupingNow() != state.SidebarGroupStatus },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						ui.MenuSeparator{},
						toggle("sidebar-show-archived", func() string { return locales.SidebarArchived(cx) }, app.ShowArchived.Get, func() { app.ShowArchived.Update(func(v bool) bool { return !v }) }),
					}
				},
			},
			core.Show{
				When: byProject,
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						toggle("sidebar-active-first", func() string { return locales.SidebarActiveFirst(cx) }, app.SidebarActiveFirst.Get, func() { app.SidebarActiveFirst.Update(func(v bool) bool { return !v }) }),
						toggle("sidebar-nested", func() string { return locales.SidebarNested(cx) }, sh.SidebarNested.Get, persisted(sh.SidebarNested)),
						core.Show{When: func() bool { return !app.Workbench() }, Then: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TestID: "sidebar-fold-projects",
								TextFunc: func() string {
									if sh.ProjectsFolded() {
										return locales.SidebarExpandProjects(cx)
									}
									return locales.SidebarCollapseProjects(cx)
								},
								OnSelect: func() { sh.FoldProjects(!core.Untracked(cx, sh.ProjectsFolded)) },
							}
						}},
					}
				},
			},
			ui.MenuSeparator{},
			provenance(state.SidebarHideAutomation, "sidebar-hide-automation", func() string { return locales.SidebarHideAutomation(cx) }),
			provenance(state.SidebarHideCLI, "sidebar-hide-cli", func() string { return locales.SidebarHideCLI(cx) }),
			provenance(state.SidebarHideOtherClient, "sidebar-hide-other-client", func() string { return locales.SidebarHideOtherClient(cx) }),
			core.Show{When: sh.AnyUnread, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					ui.MenuSeparator{},
					motion.MenuItem{TestID: "sidebar-read-all", TextFunc: func() string { return locales.WorkspaceMarkAllRead(cx) }, Icon: lucide.CheckCheck, OnSelect: func() { sh.MarkAllRead() }},
				}
			}},
		},
	}
}

// filterRow is the field that filters the list by title, shown from the list's options and while it holds text.
func filterRow(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool]) core.Node {
	if app.Workbench() {
		return core.Group{}
	}
	return motion.Reveal{
		When: func() bool { return filterShown.Get() || app.SidebarFilter.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style:    core.Style{Margin: core.Edges{Right: 10, Bottom: 6, Left: 10}, FlexShrink: core.NoShrink},
				Children: []core.Node{filterField(cx, app)},
			}
		},
	}
}

func filterField(cx *core.Scope, app *state.AppState) core.Node {
	label := func() string {
		if app.Workbench() {
			return locales.SidebarSearch(cx)
		}
		return locales.SidebarFilterPlaceholder(cx)
	}
	field := motion.Input{
		TestID: "sidebar-filter", Value: app.SidebarFilter.Get, OnChange: app.SidebarFilter.Set,
		AutoFocus: !app.Workbench(), PlaceholderFunc: label, LabelFunc: label, Style: core.Style{Height: core.Pt(28)},
	}
	if !app.Workbench() {
		return field
	}
	colors := ui.ColorsOf(cx)
	focused := core.NewSignal(cx, false)
	editor := &core.Ref{}
	clear := func() { app.SidebarFilter.Set("") }
	field.Ref = editor
	field.OnFocus = func() { focused.Set(true) }
	field.OnBlur = func() { focused.Set(false) }
	field.Style = core.Style{Height: core.Pt(32), Padding: core.Symmetric(0, 27), CornerRadius: 7}
	field.StyleFunc = func() core.Style {
		if focused.Get() {
			return core.Style{Background: colors.Background()}
		}
		return core.Style{Background: ui.Alpha(colors.Text(), 0.06), BorderColor: core.Transparent}
	}
	return core.View{Children: []core.Node{
		field,
		core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(8), Top: core.Pt(9), PointerEvents: core.PointerEventsNone}, Children: []core.Node{theme.Icon(lucide.Search, 14, colors.Muted)}},
		core.Show{When: func() bool { return app.SidebarFilter.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(2), Top: core.Pt(2)}, Children: []core.Node{
				motion.IconButton{TestID: "sidebar-filter-clear", Icon: lucide.X, LabelFunc: func() string { return locales.TerminalClear(cx) }, Size: 28, IconSize: 14, OnPress: func() { clear(); editor.Focus() }},
			}}
		}},
		core.Show{When: focused.Get, Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { clear(); editor.Blur() })
			return nil
		}},
	}}
}

func setGrouping(app *state.AppState, mode string) {
	_ = app.Shell.SidebarGrouping.Set(mode)
	_ = app.Shell.SidebarProjectHint.Set(false)
}

// workbenchGroups chooses what groups the list. The chosen tab says its name and the others show their icon, as four names do not fit in the list's width.
func workbenchGroups(cx *core.Scope, app *state.AppState) core.Node {
	if !app.Workbench() {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	tab := func(mode string, icon func() *core.SVG, title, label func(*core.Scope) string) core.Node {
		selected := func() bool { return app.Shell.GroupingNow() == mode }
		name := func() string { return label(cx) }
		return motion.Button{
			TestID: "workbench-group-" + mode, Selected: selected, LabelFunc: name, Tooltip: core.Text{ContentFunc: name},
			OnPress: func(core.PressEvent) { setGrouping(app, mode) },
			Style:   core.Style{Height: core.Pt(28), CornerRadius: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Padding: core.Symmetric(0, 4), Background: colors.Background(), Color: colors.Text()}
				}
				return core.Style{Width: core.Pt(30), FlexShrink: core.NoShrink, Hover: &core.Style{Background: colors.Hover()}}
			},
			Children: []core.Node{core.Show{When: selected, Then: func(cx *core.Scope) core.Node {
				return core.Text{ContentFunc: func() string { return title(cx) }, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold}}
			}, Else: func(*core.Scope) core.Node { return theme.Icon(icon, 15, colors.Muted) }}},
		}
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink, Padding: core.Edges{Top: 1, Right: 10, Bottom: 4, Left: 10}}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2, Padding: core.Symmetric(2, 2), CornerRadius: 8}, StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(colors.Text(), 0.05)} }, Children: []core.Node{
			tab(state.SidebarGroupProject, lucide.FolderGit2, locales.BoardProject, locales.ShellGroupByProject),
			tab(state.SidebarGroupStatus, lucide.ListChecks, locales.DaemonStatus, locales.ShellGroupByStatus),
			tab(state.SidebarGroupTimeline, lucide.CalendarDays, locales.InboxSnoozeTime, locales.ShellGroupByTime),
			tab(state.SidebarGroupTopic, lucide.Shapes, locales.TopicTitle, locales.ShellGroupByTopic)}},
		core.Show{When: func() bool { return app.Shell.GroupingNow() == state.SidebarGroupProject }, Then: func(cx *core.Scope) core.Node {
			folded := app.Shell.ProjectsFolded
			label := func() string {
				if folded() {
					return locales.SidebarExpandProjects(cx)
				}
				return locales.SidebarCollapseProjects(cx)
			}
			return motion.Button{TestID: "sidebar-quick-fold", LabelFunc: label, Tooltip: core.Text{ContentFunc: label},
				OnPress:   func(core.PressEvent) { app.Shell.FoldProjects(!core.Untracked(cx, folded)) },
				Style:     core.Style{Height: core.Pt(28), Width: core.Pt(26), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 7},
				StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
				Children: []core.Node{core.Icon{SVGFunc: func() *core.SVG {
					if folded() {
						return lucide.ChevronsUpDown()
					}
					return lucide.ChevronsDownUp()
				}, Style: core.Style{Width: core.Pt(15), Height: core.Pt(15)}, StyleFunc: theme.Colored(colors.Muted)}},
			}
		}},
	}}
}

// projectHint offers a user of the former workspace list, once, to group the list by project as it was.
func projectHint(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return core.Show{
		When: func() bool {
			return sh.SidebarProjectHint.Get() && sh.GroupingNow() != state.SidebarGroupProject
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "sidebar-project-hint",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Margin: core.Edges{Right: 10, Bottom: 6, Left: 10}, Padding: core.Edges{Left: 4}, CornerRadius: 8, BorderWidth: 1, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					motion.Action{
						TestID:   "sidebar-project-hint-apply",
						TextFunc: func() string { return locales.SidebarProjectHint(cx) },
						Icon:     lucide.FolderGit2,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						Flex:     1,
						OnPress:  func() { sh.AnswerProjectHint(true) },
					},
					motion.IconButton{
						TestID:    "sidebar-project-hint-dismiss",
						Icon:      lucide.X,
						Size:      24,
						IconSize:  13,
						LabelFunc: func() string { return locales.ActionClose(cx) },
						OnPress:   func() { sh.AnswerProjectHint(false) },
					},
				},
			}
		},
	}
}

// topicOffer says over the list grouped by topic that a model can sort it and what it reads, with the button that switches that on and one that puts the offer away, and then that it is at it.
func topicOffer(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: app.Topics.OfferShown, Then: func(cx *core.Scope) core.Node {
		return core.View{
			TestID:    "sidebar-topic-offer",
			Style:     core.Style{Gap: 8, Margin: core.Edges{Right: 10, Bottom: 6, Left: 10}, Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
			Children: []core.Node{
				core.Text{ContentFunc: func() string { return sidebar.TopicOfferText(cx, app) }, Style: core.Style{FontSize: 12, LineHeight: 17}, StyleFunc: theme.Colored(colors.Muted)},
				core.Show{When: func() bool { return !app.Topics.On() }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
						motion.Action{
							TestID:   "sidebar-topic-turn-on",
							TextFunc: func() string { return locales.TopicTurnOn(cx) },
							Icon:     lucide.Sparkles,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							Flex:     1,
							OnPress:  func() { app.Topics.SetOn(cx, true) },
						},
						motion.IconButton{
							TestID:    "sidebar-topic-by-hand",
							Icon:      lucide.X,
							Size:      28,
							IconSize:  13,
							LabelFunc: func() string { return locales.ActionClose(cx) },
							OnPress:   func() { _ = app.Topics.ByHand.Set(true) },
						},
					}}
				}},
			},
		}
	}}
}
