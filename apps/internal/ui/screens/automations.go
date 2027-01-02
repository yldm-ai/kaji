package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AutomationsScreen holds what runs without the user: the Schedules tab (with its triggers), the Workflows tab, each with its actions at the end of the tab row, and what came of the schedules' runs.
func AutomationsScreen(cx *core.Scope, app *state.AppState) core.Node {
	tabs := func() []ui.Option[string] {
		options := []ui.Option[string]{
			{Value: state.AutomationsSchedules, Icon: lucide.CalendarClock, Label: locales.NavSchedules(cx), TestID: "automations-tab-schedules"},
			{Value: state.AutomationsWorkflows, Icon: lucide.Workflow, Label: locales.NavWorkflows(cx), TestID: "automations-tab-workflows"},
		}
		if app.ScheduleResults.Available() {
			options = append(options, ui.Option[string]{Value: state.AutomationsResults, Icon: lucide.Inbox, Label: locales.NavScheduleResults(cx), TestID: "automations-tab-results"})
		}
		return options
	}
	layout := func(cx *core.Scope, tab func(*core.Scope, *state.AppState) (core.Node, core.Node)) core.Node {
		actions, body := tab(cx, app)
		return core.View{
			Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
			Children: []core.Node{
				screenTabs(cx, "automations-tabs", tabs, app.AutomationsTab, actions),
				automationSpend(cx, app),
				body,
			},
		}
	}
	return core.View{
		TestID: "automations-surface",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			app.AutomationsTab.Get()
		})},
		Children: []core.Node{
			ScreenHeader(cx, app, lucide.Timer, func() string { return locales.NavAutomations(cx) }, nil),
			core.Show{
				When: func() bool { return app.AutomationsTab.Get() == state.AutomationsWorkflows },
				Then: func(cx *core.Scope) core.Node { return layout(cx, workflowsTab) },
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							return app.AutomationsTab.Get() == state.AutomationsResults && app.ScheduleResults.Available()
						},
						Then: func(cx *core.Scope) core.Node { return layout(cx, scheduleResultsTab) },
						Else: func(cx *core.Scope) core.Node { return layout(cx, schedulesTab) },
					}
				},
			},
		},
	}
}

// screenTabs is the row of a destination's tabs under its header, with trailing (nil for none) at its end, or on its own line on a phone.
func screenTabs(cx *core.Scope, testID string, options func() []ui.Option[string], tab *core.Signal[string], trailing core.Node) core.Node {
	if core.Untracked(cx, compactMemo(cx).Get) {
		return Pages.Use(cx).Tabs(cx, testID, options, tab, trailing)
	}
	children := []core.Node{
		motion.Tabs[string]{TestID: testID, OptionsFunc: options, Value: tab.Get, OnChange: tab.Set, Style: core.Style{Wrap: core.Wrap, MaxWidth: core.Pct(100)}, TabStyle: core.Style{MinHeight: core.Pt(38), Padding: core.Symmetric(6, 12)}},
	}
	if trailing != nil {
		children = append(children, trailing)
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Wrap:           core.Wrap,
			Gap:            8,
			Padding:        core.Symmetric(8, 16),

			FlexShrink: core.NoShrink,
		},

		Children: children,
	}
}

// projectsCleanup is Projects' Cleanup tab: the worktree workspaces to clean up (cleanupView).
func projectsCleanup(cx *core.Scope, app *state.AppState) core.Node {
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style:     core.Style{MaxWidth: core.Pt(1240), Width: core.Pct(100), AlignSelf: core.AlignCenter},
				StyleFunc: compactPadding(cx, compactMemo(cx), core.All(20)),
				Children:  []core.Node{cleanupView(cx, app)},
			},
		},
	}
}

// projectsArchived is Projects' Archived tab: the archived workspaces the sidebar shows under Show archived, each opened or restored in place.
func projectsArchived(cx *core.Scope, app *state.AppState) core.Node {
	archived := core.NewMemoFunc(cx, func() []protocol.Workspace { return state.ArchivedWorkspaces(app.Workspaces.Get()) }, nil)
	projectName := func(id string) string {
		for _, p := range app.Projects.Get() {
			if p.ID == id {
				return p.Name
			}
		}
		return ""
	}
	return core.Show{
		When: func() bool { return len(archived.Get()) == 0 },
		Then: func(cx *core.Scope) core.Node {
			return centeredEmpty(cx, "archive", func() string { return locales.ProjectsArchivedEmpty(cx) }, nil)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style:     core.Style{AlignItems: core.AlignCenter},
						StyleFunc: compactPadding(cx, compactMemo(cx), core.All(24)),
						Children: []core.Node{
							core.View{
								TestID: "projects-archived",
								Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720)},
								Children: []core.Node{
									motion.FormSection{
										Children: []core.Node{
											motion.Near[protocol.Workspace, string]{Items: archived.Get, Key: func(w protocol.Workspace) string { return w.ID }, Equal: state.EqualWorkspace, Height: 56, Lined: true,
												Row: func(cx *core.Scope, item func() protocol.Workspace) core.Node {
													id := item().ID
													return motion.FormRow{
														TestID:    "projects-archived-" + id,
														TitleFunc: func() string { return item().Title },
														DetailFunc: func() string {
															w := item()
															detail := projectName(w.ProjectID)
															if w.Branch != "" {
																detail = joinDetail(detail, w.Branch)
															}
															if w.ArchivedAt != nil {
																detail = joinDetail(detail, w.ArchivedAt.Local().Format("2006-01-02 15:04"))
															}
															return detail
														},
														Control: motion.Under{Node: core.View{
															Style: core.Style{Direction: core.Row, Gap: 6},
															Children: []core.Node{
																motion.Action{
																	TestID:   "projects-archived-open-" + id,
																	TextFunc: func() string { return locales.ShellOpen(cx) },
																	Variant:  ui.ButtonGhost,
																	Size:     ui.SizeSmall,
																	OnPress:  func() { app.SelectWorkspace(id) },
																},
																motion.Action{
																	TestID:   "projects-archived-restore-" + id,
																	TextFunc: func() string { return locales.ActionUnarchive(cx) },
																	Icon:     lucide.RotateCcw,
																	Variant:  ui.ButtonSecondary,
																	Size:     ui.SizeSmall,
																	OnPress:  func() { app.UnarchiveWorkspace(id) },
																},
															},
														}},
													}
												}},
										},
									},
								},
							},
						},
					},
				},
			}
		},
	}
}

// joinDetail joins two parts of a row's detail line with a middle dot, leaving out an empty one.
func joinDetail(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}
