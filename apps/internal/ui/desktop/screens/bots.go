package screens

import (
	"cmp"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	deskworkspace "github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/handorder"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotsScreen renders the Orca Bots shell header plus either the selected Bot workspace,
// the selected Bot Group chat, the Bots Hub directory (when bots/groups exist), or the empty welcome screen.
func BotsScreen(cx *core.Scope, app *state.AppState) core.Node {
	confirms := screens.NewBotsConfirms(cx)
	headerTrailing := core.View{
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return app.Bots.SelectedBot() == nil && app.Bots.SelectedGroup() == nil
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							motion.Action{
								TestID:   "team-header-projects-btn",
								TextFunc: func() string { return locales.NavProjects(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.OpenProjects(state.ProjectsTabList) },
							},
							motion.Action{
								TestID:   "team-header-import-btn",
								TextFunc: func() string { return locales.TeamImport(cx) },
								Icon:     lucide.GitBranch,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Shell.TeamImportOpen.Set(true) },
							},
							core.Show{When: func() bool { return len(app.Projects.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "team-header-new-task-btn", TextFunc: func() string { return locales.FlowNew(cx) }, Icon: lucide.Plus, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() {
									if p := app.Home.Project(); p != nil {
										app.Home.SetProject(p.ID)
										app.ActiveNav.Set(state.NavHome)
										app.Home.FocusDispatch.Set(true)
									}
								}}
							}},
						},
					}
				},
			},
		},
	}

	return core.View{
		TestID: "screen-bots",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			if app.Bots.SelectedGroupID.Get() != "" {
				app.Bots.ActiveGroupTab.Get()
			} else if app.Bots.SelectedBotID.Get() != "" {
				app.Bots.ActiveTab.Get()
			}
		})},
		Children: []core.Node{
			screens.ScreenHeader(cx, app, lucide.UsersRound, func() string { return locales.PhoneTeam(cx) }, headerTrailing),
			core.Show{
				When: func() bool { return app.Bots.SelectedGroup() != nil },
				Then: func(cx *core.Scope) core.Node {
					return screens.PerSelection(app.Bots.SelectedGroupID.Get, func(cx *core.Scope) core.Node { return botGroupScreen(cx, app, confirms.Group) })
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return app.Bots.SelectedBot() != nil },
						Then: func(cx *core.Scope) core.Node {
							return screens.PerSelection(app.Bots.SelectedBotID.Get, func(cx *core.Scope) core.Node { return botWorkspaceScreen(cx, app, confirms.DeleteBot) })
						},
						Else: func(cx *core.Scope) core.Node {
							return projectTeamHub(cx, app)
						},
					}
				},
			},
		},
	}
}

// projectTeamHub has the projects first and the bots and groups below them. Each card counts only work that carries its project ID.
func projectTeamHub(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	cx.Effect(func() {
		for _, p := range app.Projects.Get() {
			if p.ID != "" {
				app.Boards.Load(p.ID)
			}
		}
	})
	type summary struct {
		project                           protocol.Project
		sessions, tasks, chat, operations int
	}
	projects := core.NewMemoFunc(cx, func() []summary {
		list := app.Projects.Get()
		byID := make(map[string]int, len(list))
		out := make([]summary, 0, len(list))
		for _, p := range list {
			if p.ID == "" {
				continue
			}
			byID[p.ID] = len(out)
			out = append(out, summary{project: p})
		}
		sessions := map[string]int{}
		for _, x := range app.Sessions.Get() {
			if !x.Archived {
				sessions[x.WorkspaceID]++
			}
		}
		for _, w := range app.Workspaces.Get() {
			if w.Archived || w.ProjectID == "" {
				continue
			}
			i, ok := byID[w.ProjectID]
			if !ok {
				i = len(out)
				byID[w.ProjectID] = i
				out = append(out, summary{project: protocol.Project{ID: w.ProjectID, Name: w.ProjectID, Path: w.Cwd}})
			}
			out[i].sessions += sessions[w.ID]
		}
		for i := range out {
			id := out[i].project.ID
			for _, board := range app.Boards.Boards(id) {
				for _, card := range app.Boards.Cards(board.ID) {
					if card.Status != protocol.BoardDone {
						out[i].tasks++
					}
				}
			}
			if team := app.Bots.ProjectTeam(id); team != nil {
				out[i].chat = len(team.MemberBotIDs)
			}
			out[i].operations = len(app.ProjectSchedules(id))
		}
		return out
	}, func(a, b []summary) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].project.ID != b[i].project.ID || a[i].project.Name != b[i].project.Name || a[i].project.Path != b[i].project.Path || a[i].sessions != b[i].sessions || a[i].tasks != b[i].tasks || a[i].chat != b[i].chat || a[i].operations != b[i].operations {
				return false
			}
		}
		return true
	}).Get
	newProject := func() { app.Shell.TeamImportOpen.Set(true) }
	openTask := func(id string) {
		app.Home.SetProject(id)
		app.ActiveNav.Set(state.NavHome)
		app.Home.FocusDispatch.Set(true)
	}
	return core.Scroll{
		TestID: "team-project-hub",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{core.View{
			Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(940), AlignSelf: core.AlignCenter, Padding: core.Edges{Top: 24, Right: 24, Bottom: 72, Left: 24}, Gap: 16},
			Children: []core.Node{
				core.Show{When: func() bool { return len(projects()) == 0 }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "team-project-empty", Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Symmetric(40, 0), Gap: 10}, Children: []core.Node{
						theme.Icon(lucide.FolderGit2, 38, colors.Muted),
						core.Text{ContentFunc: func() string { return locales.ProjectsEmpty(cx) }, Style: core.Style{FontSize: 21, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
						core.Text{ContentFunc: func() string { return locales.TeamImportHint(cx) }, Style: core.Style{FontSize: 14, MaxWidth: core.Pt(460), TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Muted)},
						motion.Action{TestID: "team-project-empty-add", TextFunc: func() string { return locales.TeamImport(cx) }, Icon: lucide.GitBranch, Variant: ui.ButtonPrimary, OnPress: newProject},
					}}
				}},
				core.Show{When: func() bool { return len(projects()) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "team-project-grid", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 14}, Children: []core.Node{
						core.EachFunc(projects, func(p summary) string { return p.project.ID }, func(a, b summary) bool {
							return a.project.ID == b.project.ID && a.project.Name == b.project.Name && a.project.Path == b.project.Path && a.sessions == b.sessions && a.tasks == b.tasks && a.chat == b.chat && a.operations == b.operations
						}, func(cx *core.Scope, item func() summary, _ func() int) core.Node {
							id := item().project.ID
							name := func() string { return cmp.Or(item().project.Name, id) }
							metric := func(text func() string) core.Node {
								return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(7, 9), CornerRadius: 10}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), Color: colors.Muted()} }, Children: []core.Node{theme.Icon(lucide.Circle, 10, colors.Accent), core.Text{ContentFunc: text, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}}}
							}
							return motion.Button{TestID: "team-project-" + id, LabelFunc: func() string { return name() }, OnPress: func(core.PressEvent) { openTask(id) }, Style: core.Style{Width: core.Pt(294), MaxWidth: core.Pct(100), AlignItems: core.AlignStart, Padding: core.All(18), Gap: 14, CornerRadius: 20, BorderWidth: 1, Hover: &core.Style{Transform: core.Transform{Scale: 1.01}}}, StyleFunc: func() core.Style {
								return core.Style{Background: core.RGBA(0xffffff, .07), BorderColor: colors.Line(), Color: colors.Text()}
							}, Children: []core.Node{
								core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Width: core.Pct(100)}, Children: []core.Node{shellkit.ProjectTile(cx, app, "team", id, name, 38, 11), core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)}, core.Text{ContentFunc: func() string { return item().project.Path }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Muted)}}}, theme.Icon(lucide.ChevronRight, 17, colors.Muted)}},
								core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 7}, Children: []core.Node{
									metric(func() string { return locales.HomeSessionCount(cx, item().sessions) }),
									metric(func() string { return locales.TeamOpenTasks(cx, item().tasks) }),
									metric(func() string { return locales.DataFileBots(cx, item().chat) }),
									metric(func() string { return locales.DataFileSchedules(cx, item().operations) }),
								}},
								motion.Action{TestID: "team-project-new-" + id, TextFunc: func() string { return locales.FlowNew(cx) }, Icon: lucide.Plus, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { openTask(id) }},
							}}
						}),
					}}
				}},
				teamBots(cx, app),
			},
		}},
	}
}

// teamBots are the bots and groups below the projects, or what stands there until there are any.
func teamBots(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{
		When: func() bool { return len(app.Bots.Bots.Get()) > 0 || len(app.Bots.Groups.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node { return botsHubListScreen(cx, app) },
		Else: func(cx *core.Scope) core.Node {
			return core.Show{When: app.Home.Starting, Then: func(cx *core.Scope) core.Node { return homeStarting(cx, app) }, Else: func(cx *core.Scope) core.Node { return botsEmptyScreen(cx, app) }}
		},
	}
}

func botsHubListScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bots-hub-list",
		Style:  core.Style{Padding: core.Edges{Top: 16}, Gap: 20},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{theme.Textf(func() string { return locales.BotsSectionTitle(cx) }, 15, ui.Semibold, colors.Accent)}},
				motion.Action{TestID: "bots-header-new-group-btn", TextFunc: func() string { return locales.BotsNewGroup(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.Bots.NewBotGroupOpen.Set(true) }},
				motion.Action{TestID: "bots-header-new-btn", TextFunc: func() string { return locales.BotsNewBot(cx) }, Icon: lucide.Plus, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.Bots.OpenNewBot("templates") }},
			}},
			core.Show{
				When: func() bool { return len(app.Bots.Bots.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "guild-party",
						Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 16}, Children: []core.Node{
							core.EachFunc(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, state.EqualBot,
								func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
									b0 := item()
									glow := core.Style{CornerRadius: 28, Hover: &core.Style{Background: core.RGBA(0x52decc, .12)}, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x52decc, .24), core.Transparent)}}
									plate, name := core.Style{Background: motion.Deep(), BorderWidth: 1, BorderColor: motion.Gilt()}, motion.Gilt
									if app.Workbench() {
										glow, plate, name = core.Style{CornerRadius: 10, Hover: &core.Style{Background: ui.Alpha(colors.Text(), .06)}}, core.Style{}, colors.Text
									}
									card := func() core.Node {
										return motion.Button{
											TestID:    "bots-hub-row-" + b0.Handle,
											LabelFunc: func() string { return item().Name },
											OnPress:   func(core.PressEvent) { app.Bots.SelectBot(item().ID) },
											Style:     core.Style{AlignItems: core.AlignCenter, Width: core.Pt(250), MaxWidth: core.Pct(100), Gap: 6, Padding: core.Symmetric(10, 8)}.Merge(glow),
											Children: []core.Node{
												core.Dynamic(func(cx *core.Scope) core.Node {
													w := core.Points(162)
													if len(app.Bots.Bots.Get()) <= 3 {
														w = 230
													}
													return motion.Miniature([]string{"party-maker", "party-pilot", "party-scout"}[crc32.ChecksumIEEE([]byte(b0.ID))%3], w, w*1.4)
												}),
												core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, CornerRadius: 25, Padding: core.Symmetric(7, 14)}.Merge(plate), Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 16, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(name)},
													core.Show{When: func() bool { return item().NeedsYouCount > 0 }, Then: func(cx *core.Scope) core.Node {
														return motion.Badge{TextFunc: func() string { return strconv.Itoa(item().NeedsYouCount) }, Variant: ui.BadgeAccent}
													}},
												}},
												core.Text{ContentFunc: func() string { return "@" + item().Handle }, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)},
												core.Show{When: func() bool { return item().IsPrimary }, Then: func(cx *core.Scope) core.Node {
													// A badge keeps to the start of its column by itself.
													return core.View{Children: []core.Node{motion.Badge{TestID: "bots-hub-primary-badge", TextFunc: func() string { return locales.BotsPrimaryBadge(cx) }, Variant: ui.BadgeAccent}}}
												}},
												core.Show{When: func() bool { return strings.TrimSpace(item().Purpose) != "" }, Then: func(cx *core.Scope) core.Node {
													return core.Text{ContentFunc: func() string { return item().Purpose }, MaxLines: 2, Style: core.Style{FontSize: 13, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Text)}
												}},
											},
										}
									}
									return handorder.Bot(cx, app, "bots-hub", item, core.Style{MaxWidth: core.Pct(100)}, card)
								}),
						}}
				},
			},
			core.Show{When: func() bool { return app.Bots.PrimaryBot() != nil && app.Bots.Alone() }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "bots-first-team", Style: core.Style{AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsStarterTeamTitle(cx) }, Style: core.Style{FontSize: 20, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Text)},
					core.Text{ContentFunc: func() string { return locales.BotsStarterTeamBody(cx) }, Style: core.Style{FontSize: 13.5, MaxWidth: core.Pt(460), TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Muted)},
					starterTeamButton(cx, app),
				}}
			}},
			core.Show{
				When: func() bool { return len(app.Bots.Groups.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
						theme.Textf(func() string { return locales.BotsGroupsHeading(cx) }, 15, ui.Semibold, colors.Accent),
						core.EachFunc(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID }, state.EqualBotGroup,
							func(cx *core.Scope, item func() protocol.BotGroup, _ func() int) core.Node {
								g0 := item()
								return motion.Button{
									TestID:    "bots-hub-group-" + g0.ID,
									LabelFunc: func() string { return item().Name },
									OnPress:   func(core.PressEvent) { app.Bots.SelectGroup(item().ID) },
									Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
									StyleFunc: func() core.Style {
										return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
											Children: []core.Node{
												motion.Miniature("guild", 74, 52),
												core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}},
											},
										},
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
											Children: []core.Node{
												core.Text{ContentFunc: func() string { return strconv.Itoa(len(item().MemberBotIDs)) }, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Faint)},
												theme.Icon(lucide.ChevronRight, 14, colors.Faint),
											},
										},
									},
								}
							}),
					},
					}
				},
			},
		},
	}
}

func botsEmptyScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bots-empty-state",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24), Gap: 12},
		Children: []core.Node{
			motion.Miniature("guild", 206, 124),
			core.Text{
				ContentFunc: func() string { return locales.BotsEmptyTitle(cx) },
				Style:       core.Style{FontSize: 20, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter},
				StyleFunc:   theme.Colored(colors.Text),
			},
			core.Text{
				ContentFunc: func() string { return locales.BotsEmptyBody(cx) },
				Style:       core.Style{FontSize: 13.5, MaxWidth: core.Pt(460), TextAlign: core.TextAlignCenter},
				StyleFunc:   theme.Colored(colors.Muted),
			},
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 8},
				Children: []core.Node{
					motion.Action{
						TestID:   "bots-empty-new-btn",
						TextFunc: func() string { return locales.BotsNewBot(cx) },
						Variant:  ui.ButtonPrimary,
						OnPress:  func() { app.Bots.OpenNewBot("templates") },
					},
					motion.Action{
						TestID:   "bots-empty-import-btn",
						TextFunc: func() string { return locales.BotsModalTabImport(cx) },
						Variant:  ui.ButtonSecondary,
						OnPress:  func() { app.Bots.OpenNewBot("import") },
					},
				},
			},
		},
	}
}

// starterTeamButton is for a device that may make bots.
func starterTeamButton(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceWrite) }, Then: func(cx *core.Scope) core.Node {
		return motion.Action{
			TestID:   "bots-starter-team-btn",
			TextFunc: func() string { return locales.BotsStarterTeamAdd(cx) },
			Variant:  ui.ButtonPrimary,
			Disabled: app.Bots.Busy.Get,
			OnPress:  func() { formdata.AddStarterTeam(cx, app) },
		}
	}}
}

func botWorkspaceScreen(cx *core.Scope, app *state.AppState, confirmDeleteID *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	memory := newBotMemoryEdits(cx, app)

	tabBtn := func(tab state.BotTab, labelFn func() string, badgeFn func() int) core.Node {
		active := func() bool { return app.Bots.ActiveTab.Get() == tab }
		return motion.Button{
			TestID:    "bot-tab-" + string(tab),
			LabelFunc: labelFn,
			OnPress: func(core.PressEvent) {
				app.Bots.ActiveTab.Set(tab)
				if b := app.Bots.SelectedBot(); b != nil {
					app.Bots.LoadBotDetails(b.ID)
				}
			},
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
				Padding:    core.Edges{Top: 8, Right: 12, Bottom: 9, Left: 12},
				Borders:    core.Edges{Bottom: 2},
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{
						Color:        colors.Text(),
						BorderColors: core.EdgeColors{Bottom: colors.Accent()},
					}
				}
				return core.Style{
					Color:        colors.Muted(),
					BorderColors: core.EdgeColors{Bottom: core.Transparent},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: labelFn,
					Style:       core.Style{FontSize: 13},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{FontWeight: core.FontWeightSemibold}
						}
						return core.Style{FontWeight: core.FontWeightMedium}
					},
				},
				core.Show{
					When: func() bool { return badgeFn != nil && badgeFn() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:     core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 10},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return strconv.Itoa(badgeFn()) },
									Style:       core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.OnAccent),
								},
							},
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "bot-workspace",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screens.BotDeleteDialog(cx, app, confirmDeleteID),
			core.View{
				TestID: "bot-header",
				Style:  core.Style{Padding: core.Edges{Top: 16, Bottom: 0}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(200)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													theme.Icon(lucide.Bot, 18, colors.Accent),
													core.Text{
														TestID: "bot-header-name",
														ContentFunc: func() string {
															if b := app.Bots.SelectedBot(); b != nil {
																return b.Name
															}
															return ""
														},
														Style:     core.Style{FontSize: 18, FontWeight: core.FontWeightSemibold},
														StyleFunc: theme.Colored(colors.Text),
													},
													core.Text{
														ContentFunc: func() string {
															if b := app.Bots.SelectedBot(); b != nil {
																return "@" + b.Handle
															}
															return ""
														},
														Style:     core.Style{FontSize: 13},
														StyleFunc: theme.Colored(colors.Faint),
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.IsPrimary
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID:   "bot-header-primary-badge",
																TextFunc: func() string { return locales.BotsPrimaryBadge(cx) },
																Variant:  ui.BadgeAccent,
															}
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.Provider != ""
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID: "bot-header-provider-badge",
																TextFunc: func() string {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return ""
																	}
																	return screens.BotModel(app, *b)
																},
															}
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.Paused
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID:   "bot-paused-badge",
																TextFunc: func() string { return locales.BotsPausedBadge(cx) },
																Variant:  ui.BadgeWarn,
															}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string {
													if b := app.Bots.SelectedBot(); b != nil {
														return b.Purpose
													}
													return ""
												},
												MaxLines:  2,
												Style:     core.Style{FontSize: 12.5},
												StyleFunc: theme.Colored(colors.Muted),
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
										Children: []core.Node{
											botCallAction(cx, app),
											motion.Action{
												TestID:   "bot-look-around-btn",
												TextFunc: func() string { return locales.BotsLookAround(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Busy: func() bool {
													b := app.Bots.SelectedBot()
													return b != nil && app.Bots.LookAroundRunning(b.ID)
												},
												BusyLabelFunc: func() string { return locales.BotsLookingAround(cx) },
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.RunLookAround(b.ID)
													}
												},
											},
											motion.Action{
												TestID: "bot-pause-toggle-btn",
												TextFunc: func() string {
													if b := app.Bots.SelectedBot(); b != nil && b.Paused {
														return locales.BotsResume(cx)
													}
													return locales.BotsPause(cx)
												},
												Variant: ui.ButtonSecondary,
												Size:    ui.SizeSmall,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														next := !b.Paused
														app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Paused: &next})
													}
												},
											},
											motion.IconButton{
												TestID:    "bot-delete-btn",
												Icon:      lucide.Trash,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														confirmDeleteID.Set(b.ID)
													}
												},
											},
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
								Children: []core.Node{
									tabBtn(state.BotTabMessages, func() string { return locales.BotsTabMessages(cx) }, nil),
									tabBtn(state.BotTabActivity, func() string { return locales.BotsTabActivity(cx) }, nil),
									tabBtn(state.BotTabItems, func() string { return locales.BotsTabItems(cx) }, func() int {
										if b := app.Bots.SelectedBot(); b != nil {
											return b.NeedsYouCount
										}
										return 0
									}),
									tabBtn(state.BotTabMemory, func() string { return locales.BotsTabMemory(cx) }, nil),
									tabBtn(state.BotTabAccess, func() string { return locales.BotsTabAccess(cx) }, nil),
								},
							},
						},
					},
				},
			},

			// Tab Content
			BotPage(
				core.Show{
					When: func() bool {
						return app.Bots.ActiveTab.Get() == state.BotTabMessages || app.Bots.ActiveTab.Get() == state.BotTabHome
					},
					Then: func(cx *core.Scope) core.Node { return BotHomeTab(cx, app) },
				},
				core.Show{
					When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabActivity },
					Then: func(cx *core.Scope) core.Node { return BotActivityTab(cx, app) },
				},
				core.Show{
					When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabItems },
					Then: func(cx *core.Scope) core.Node { return botItemsTab(cx, app) },
				},
				core.Show{
					When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabMemory },
					Then: func(cx *core.Scope) core.Node { return botMemoryTab(cx, app, memory) },
				},
				core.Show{
					When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabAccess },
					Then: func(cx *core.Scope) core.Node { return botAccessTab(cx, app) },
				},
			),
		},
	}
}

// BotPage is the column that shows sections of a bot. They scroll together: in a column without a scroll they would shrink, down to nothing for the conversation, which scrolls by itself.
func BotPage(sections ...core.Node) core.Node {
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Gap: 20, Padding: core.Edges{Top: 20, Right: 24, Bottom: 72, Left: 24}},
				Children: sections,
			},
		},
	}
}

// botCallAction calls the selected bot, or hangs up while it is on the line.
func botCallAction(cx *core.Scope, app *state.AppState) core.Node {
	call := app.Call
	selected := func() protocol.Bot {
		if b := app.Bots.SelectedBot(); b != nil {
			return *b
		}
		return protocol.Bot{}
	}
	onLine := func() bool { id := selected().ID; return id != "" && call.Bot().ID == id }
	return core.Show{When: func() bool { return onLine() || call.CanCallBot(selected()) }, Then: func(cx *core.Scope) core.Node {
		return motion.Action{
			TestID: "bot-call-btn",
			TextFunc: func() string {
				if onLine() {
					return locales.CallHangUp(cx)
				}
				return locales.CallStart(cx)
			},
			Variant:       ui.ButtonSecondary,
			Size:          ui.SizeSmall,
			Busy:          func() bool { return call.Opening.Get() != "" },
			BusyLabelFunc: func() string { return locales.CallConnecting(cx) },
			OnPress: func() {
				if core.Untracked(cx, onLine) {
					call.HangUp()
				} else {
					call.StartBot(app.Bots.SelectedBotID.GetUntracked())
				}
			},
		}
	}}
}

// botHomeMessages is what the open bot's home conversation shows (tracked): its last 30 messages, tool calls and errors.
func botHomeMessages(app *state.AppState) []protocol.TimelineRow {
	b := app.Bots.SelectedBot()
	if b == nil {
		return nil
	}
	return botMessages(app, *b)
}

func botMessages(app *state.AppState, b protocol.Bot) []protocol.TimelineRow {
	return screens.LastOf(screens.BotMessageRows(app, b), screens.BotMessagesShown)
}

func BotHomeTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	bot := app.Bots.SelectedBotID.GetUntracked()
	chatPrompt := screens.BotChatDraft(cx, app, bot)
	pendingNewChat := core.NewSignal(cx, false)
	screens.FillBotMessages(cx, app, func() protocol.Bot {
		if b := app.Bots.SelectedBot(); b != nil {
			return *b
		}
		return protocol.Bot{}
	}, func() bool { return !pendingNewChat.Get() })
	workerOpen := core.NewSignal(cx, false)
	workerPrompt := screens.BotWorkerDraft(cx, app)
	workerProject := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = app.Bots.SelectedBotID.Get()
		cx.Untrack(func() { pendingNewChat.Set(false) })
	})
	app.ReturnUnsent(cx, func() string { return state.UnsentToBot(bot) }, chatPrompt, func(u state.Unsent) { pendingNewChat.Set(u.NewChat) })

	needsYou := core.NewMemoFunc(cx, func() []protocol.BotItem {
		var out []protocol.BotItem
		for _, it := range app.Bots.Items.Get() {
			if it.Status == protocol.BotItemNeedsYou {
				out = append(out, it)
			}
		}
		return out
	}, nil)

	conversation := &followEnd{}
	sendChat := func(forceNew bool) {
		b := app.Bots.SelectedBot()
		if b == nil {
			return
		}
		text := strings.TrimSpace(chatPrompt.GetUntracked())
		if text == "" {
			if forceNew {
				pendingNewChat.Set(true)
			}
			return
		}
		useNew := forceNew || pendingNewChat.GetUntracked()
		pendingNewChat.Set(false)
		app.Bots.ChatWithOptions(b.ID, text, useNew)
		chatPrompt.Set("")
		conversation.toEnd()
	}

	homeMessages := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if app.Bots.ActiveTab.Get() == state.BotTabHome {
			if b := app.Bots.SelectedBot(); b != nil {
				return screens.LastOf(screens.BotRows(app, *b), screens.BotMessagesShown)
			}
			return nil
		}
		return botHomeMessages(app)
	}, nil)

	homePendingPerms := core.NewMemoFunc(cx, func() []protocol.SessionPermissionRequest {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		if ag := app.Bots.BotHomeSession(*b); ag != nil {
			return ag.PendingPermissions
		}
		return nil
	}, nil)

	homeQuestions := core.NewMemoFunc(cx, func() []state.SlotCard {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		ag := app.Bots.BotHomeSession(*b)
		if ag == nil {
			return nil
		}
		var out []state.SlotCard
		for _, q := range ag.PendingQuestions {
			out = append(out, state.SlotCard{Origin: app.ActiveHostID.Get(), Key: "question:" + q.ID, Kind: state.SlotQuestion, Session: *ag, Question: q, Since: q.CreatedAt})
		}
		return out
	}, nil)

	workers := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		return app.Bots.BotWorkers(b.ID)
	}, nil)

	return core.View{
		TestID: "bot-home-tab",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			// Unified quick chat composer card + Delegate worker toggle
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						TestID: "bot-home-chat-card",
						Style:  core.Style{CornerRadius: 12, BorderWidth: 1, Overflow: core.Hidden},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									b := app.Bots.SelectedBot()
									return b != nil && b.HomeSessionID != "" && !pendingNewChat.Get()
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "bot-home-session-card",
										Style:  core.Style{Padding: core.Edges{Top: 12, Right: 14, Bottom: 12, Left: 14}, Gap: 10},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return locales.BotsHomeSessionTitle(cx) },
																Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
																StyleFunc:   theme.Colored(colors.Text),
															},
															core.Show{
																When: func() bool {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return false
																	}
																	ag := app.Bots.BotHomeSession(*b)
																	return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
																},
																Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 12} },
															},
															core.Text{
																ContentFunc: func() string {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return ""
																	}
																	if ag := app.Bots.BotHomeSession(*b); ag != nil {
																		return screens.BotSessionStatusLabel(cx, ag.Status)
																	}
																	return ""
																},
																Style:     core.Style{FontSize: 11.5},
																StyleFunc: theme.Colored(colors.Faint),
															},
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															if b == nil {
																return false
															}
															ag := app.Bots.BotHomeSession(*b)
															return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Action{
																TestID:   "bot-home-stop-btn",
																TextFunc: func() string { return locales.SessionStop(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																		app.Bots.StopSession(b.HomeSessionID)
																	}
																},
															}
														},
													},
												},
											},
											core.Show{
												When: func() bool { return len(homePendingPerms.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														TestID: "bot-home-permissions",
														Style:  core.Style{Gap: 6},
														Children: []core.Node{
															core.EachFunc(homePendingPerms.Get, func(p protocol.SessionPermissionRequest) string { return p.ID }, state.EqualPermissionRequest,
																func(cx *core.Scope, item func() protocol.SessionPermissionRequest, index func() int) core.Node {
																	guarded := state.GuardCard(cx, func() string { return strconv.Itoa(index()) })
																	p0 := item()
																	return core.View{
																		TestID: "bot-home-perm-" + p0.ID,
																		Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
																		StyleFunc: func() core.Style {
																			return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
																		},
																		Children: []core.Node{
																			core.Text{
																				ContentFunc: func() string {
																					p := item()
																					if strings.TrimSpace(p.Command) != "" {
																						return protocol.ToolLabel(p.ToolName) + " · " + p.Command
																					}
																					if strings.TrimSpace(p.Description) != "" {
																						return protocol.ToolLabel(p.ToolName) + " · " + p.Description
																					}
																					return protocol.ToolLabel(p.ToolName)
																				},
																				Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
																				StyleFunc: theme.Colored(colors.Text),
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
																				Children: []core.Node{
																					motion.Action{
																						TestID:   "bot-home-perm-allow-" + p0.ID,
																						TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
																						Variant:  ui.ButtonPrimary,
																						Size:     ui.SizeSmall,
																						OnPress: guarded(func() {
																							if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																								app.ResolvePermission(b.HomeSessionID, item().ID, protocol.PermissionAllowOnce)
																							}
																						}),
																					},
																					motion.Action{
																						TestID:   "bot-home-perm-always-" + p0.ID,
																						TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
																						Variant:  ui.ButtonSecondary,
																						Size:     ui.SizeSmall,
																						OnPress: guarded(func() {
																							if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																								app.ResolvePermission(b.HomeSessionID, item().ID, protocol.PermissionAllowAlways)
																							}
																						}),
																					},
																					motion.Action{
																						TestID:   "bot-home-perm-deny-" + p0.ID,
																						TextFunc: func() string { return locales.PermissionDeny(cx) },
																						Variant:  ui.ButtonGhost,
																						Size:     ui.SizeSmall,
																						OnPress: guarded(func() {
																							if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																								app.DenyPermission(b.HomeSessionID, item().ID, "")
																							}
																						}),
																					},
																				},
																			},
																		},
																	}
																}),
														},
													}
												},
											},
											core.EachFunc(homeQuestions.Get, func(c state.SlotCard) string { return c.Key }, state.EqualSlotCard, func(cx *core.Scope, card func() state.SlotCard, _ func() int) core.Node {
												return core.View{
													TestID:    "bot-home-question",
													Style:     core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
													StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()} },
													Children:  []core.Node{deskworkspace.AttentionCard(cx, app, core.Untracked(cx, card))},
												}
											}),
											core.Show{
												When: func() bool { return len(homeMessages.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.Scroll{
														TestID:   "bot-home-messages",
														Ref:      &conversation.scroll,
														OnScroll: conversation.scrolled,
														Style:    core.Style{MaxHeight: core.Pt(440), Width: core.Pct(100)},
														Children: []core.Node{
															core.View{
																OnLayout: conversation.grown,
																Style:    core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Edges{Right: 4}},
																Children: []core.Node{
																	core.EachFunc(homeMessages.Get, func(r protocol.TimelineRow) string { return fmt.Sprintf("%d-%s", r.Sequence, r.Item.ID) }, state.EqualTimelineRow,
																		func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
																			r0 := item()
																			switch r0.Item.Type {
																			case protocol.TimelineUserMessage:
																				ownLook := func() theme.MessageLook {
																					// A faint tint of the accent, which the card's surface does not wash out in either theme.
																					if cx.Dark() {
																						return theme.MessageLookOf(cx, core.RGBA(0x0a84ff, 0.22))
																					}
																					return theme.MessageLookOf(cx, core.RGBA(0x007aff, 0.10))
																				}
																				// The owner's messages read as compact bubbles at the end of the row, apart from the bot's replies.
																				return core.View{
																					Style: core.Style{AlignSelf: core.AlignEnd, MaxWidth: core.Pct(80), Padding: core.Symmetric(8, 12), CornerRadius: 12},
																					StyleFunc: func() core.Style {
																						return core.Style{Background: ownLook().Fill}
																					},
																					Children: []core.Node{
																						core.Text{
																							ContentFunc: func() string { return screens.StripBotInternalContext(item().Item.Text) },
																							Style:       core.Style{FontSize: 13},
																							StyleFunc:   theme.Colored(func() core.Color { return ownLook().Text }),
																							Selectable:  core.SelectableOn,
																						},
																					},
																				}
																			case protocol.TimelineToolCall:
																				return core.View{
																					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
																					StyleFunc: func() core.Style {
																						return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																					},
																					Children: []core.Node{
																						theme.Icon(lucide.Wrench, 12, colors.Muted),
																						core.Text{
																							ContentFunc: func() string { return protocol.ToolLabel(item().Item.ToolName) },
																							MaxLines:    1,
																							Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
																							StyleFunc:   theme.Colored(colors.Muted),
																						},
																						theme.ToolStatusMark(cx, func() protocol.TimelineItem { return item().Item }),
																					},
																				}
																			case protocol.TimelineError:
																				return core.View{
																					Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
																					Children: []core.Node{
																						theme.Icon(lucide.CircleAlert, 13, colors.Danger),
																						core.Text{
																							ContentFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																							Style:       core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																							StyleFunc:   theme.Colored(colors.Danger),
																						},
																					},
																				}
																			case protocol.TimelineTurnInterrupted:
																				return workspace.TurnInterruptedRow(cx, item)
																			default:
																				return reading.Text(cx, app, ui.TextView{
																					MarkdownFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																					Selectable:   true,
																				})
																			}
																		}),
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
							core.Show{
								When: func() bool {
									b := app.Bots.SelectedBot()
									return b != nil && b.HomeSessionID != "" && !pendingNewChat.Get()
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }}
								},
							},
							core.View{
								Style: core.Style{Padding: core.All(10), Gap: 8},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-chat-input",
										Value:           chatPrompt.Get,
										OnChange:        chatPrompt.Set,
										OnSubmit:        func(string) { sendChat(false) },
										PlaceholderFunc: func() string { return locales.BotsChatPlaceholder(cx) },
									},
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													motion.Action{
														TestID:   "bot-worker-toggle-btn",
														Icon:     lucide.GitBranch,
														TextFunc: func() string { return locales.BotsSpawnWorker(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress:  func() { workerOpen.Update(func(v bool) bool { return !v }) },
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.HomeSessionID != ""
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Action{
																TestID:   "bot-chat-new-btn",
																TextFunc: func() string { return locales.BotsNewChat(cx) },
																Variant:  ui.ButtonGhost,
																Size:     ui.SizeSmall,
																OnPress:  func() { sendChat(true) },
															}
														},
													},
												},
											},
											motion.Action{
												TestID:   "bot-chat-send-btn",
												TextFunc: func() string { return locales.BotsSendChat(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Disabled: screens.Blank(chatPrompt),
												OnPress:  func() { sendChat(false) },
											},
										},
									},
								},
							},
						},
					},

					// Inline Delegate Worker drawer
					motion.Reveal{
						When: workerOpen.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-worker-panel",
								Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(app.Projects.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return motion.Select[string]{
														TestID:    "bot-worker-project",
														LabelFunc: func() string { return locales.HomeProject(cx) },
														Value:     workerProject.Get,
														OnChange:  workerProject.Set,
														OptionsFunc: func() []ui.Option[string] {
															projs := app.Projects.Get()
															opts := make([]ui.Option[string], 0, len(projs)+1)
															opts = append(opts, ui.Option[string]{Value: "", Label: "—"})
															for _, p := range projs {
																opts = append(opts, ui.Option[string]{Value: p.ID, Label: p.Name})
															}
															return opts
														},
													}
												},
											},
											core.View{
												Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
												Children: []core.Node{
													motion.Input{
														TestID:          "bot-worker-prompt",
														Value:           workerPrompt.Get,
														OnChange:        workerPrompt.Set,
														PlaceholderFunc: func() string { return locales.BotsWorkerPromptPlaceholder(cx) },
													},
												},
											},
											motion.Action{
												TestID:   "bot-worker-spawn-btn",
												TextFunc: func() string { return locales.BotsWorkerStart(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.WorkerBusy.Get,
												Disabled: screens.Blank(workerPrompt),
												OnPress: func() {
													b := app.Bots.SelectedBot()
													p := strings.TrimSpace(workerPrompt.GetUntracked())
													if b == nil || p == "" {
														return
													}
													putBack := screens.TakeDraft(workerPrompt)
													app.Bots.SpawnWorker(protocol.BotWorkerSpawnRequest{
														BotID:     b.ID,
														ProjectID: workerProject.GetUntracked(),
														Prompt:    p,
													}, func() { putBack(); workerOpen.Set(true) })
													workerOpen.Set(false)
												},
											},
										},
									},
								},
							}
						},
					},

					// Active Workers spawned by this bot
					core.Show{
						When: func() bool { return len(workers.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-active-workers",
								Style:  core.Style{Gap: 6},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsActiveWorkers(cx) },
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
										StyleFunc:   theme.Colored(colors.Muted),
									},
									core.EachFunc(workers.Get, func(a protocol.SessionSnapshot) string { return a.ID }, state.EqualSessionSnapshot,
										func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
											ag0 := item()
											return motion.Button{
												TestID:    "bot-worker-row-" + ag0.ID,
												LabelFunc: func() string { return item().Title },
												OnPress: func(core.PressEvent) {
													ag := item()
													if ag.WorkspaceID != "" {
														app.SelectWorkspace(ag.WorkspaceID)
														app.SelectSession(ag.ID)
													}
												},
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
												},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
													core.Text{ContentFunc: func() string { return screens.BotSessionStatusLabel(cx, item().Status) }, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Faint)},
												},
											}
										}),
								},
							}
						},
					},
				},
			},

			// Needs You section
			core.View{
				TestID: "bot-needs-you-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsNeedsYou(cx) },
						Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Text),
					},
					core.Show{
						When: func() bool { return len(needsYou.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsNeedsYouEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.EachFunc(needsYou.Get, func(it protocol.BotItem) string { return it.ID }, state.EqualBotItem,
										func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
											return botItemCard(cx, app, item, true)
										}),
								},
							}
						},
					},
				},
			},

			// Look Around Suggestions section
			core.View{
				TestID: "bot-suggestions-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsLookAroundTitle(cx) },
						Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Text),
					},
					core.Show{
						When: func() bool { return len(app.Bots.Suggestions.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsLookAroundEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.EachFunc(app.Bots.Suggestions.Get, func(s protocol.BotSuggestion) string { return s.ID }, state.EqualBotSuggestion,
										func(cx *core.Scope, item func() protocol.BotSuggestion, _ func() int) core.Node {
											sug := item()
											return core.View{
												TestID: "bot-suggestion-" + sug.ID,
												Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 6},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
													core.Text{ContentFunc: func() string { return protocol.PlainMarkdown(item().Reason) }, Style: core.Style{FontSize: 12.5, LineHeight: 18}, StyleFunc: theme.Colored(colors.Muted)},
													core.View{
														Style: core.Style{Direction: core.Row, Gap: 6},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-suggestion-accept-" + sug.ID,
																TextFunc: func() string { return locales.BotsSuggestionAccept(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress:  func() { app.Bots.AcceptSuggestion(sug.ID) },
															},
															motion.Action{
																TestID:   "bot-suggestion-dismiss-" + sug.ID,
																TextFunc: func() string { return locales.BotsSuggestionDismiss(cx) },
																Variant:  ui.ButtonGhost,
																Size:     ui.SizeSmall,
																OnPress:  func() { app.Bots.DismissSuggestion(sug.ID) },
															},
														},
													},
												},
											}
										}),
								},
							}
						},
					},
				},
			},
		},
	}
}

// BotActivityTab keeps tool calls and live work out of the bot's conversation.
// Messages remain in BotHomeTab, while this tab is the compact activity feed.
func BotActivityTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	rows := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if b := app.Bots.SelectedBot(); b != nil {
			return screens.LastOf(screens.BotActivityRows(app, *b), screens.BotMessagesShown)
		}
		return nil
	}, nil)
	return core.View{
		TestID: "bot-activity-tab",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.Show{When: func() bool {
				b := app.Bots.SelectedBot()
				if b == nil {
					return false
				}
				ag := app.Bots.BotHomeSession(*b)
				return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
			}, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "bot-activity-live", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(10), CornerRadius: 8, BorderWidth: 1}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()} }, Children: []core.Node{
					ui.Spinner{Size: 12},
					core.Text{ContentFunc: func() string { return locales.BotsGroupThinking(cx) }, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Muted)},
					motion.Action{TestID: "bot-activity-stop-btn", TextFunc: func() string { return locales.SessionStop(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() {
						if b := app.Bots.SelectedBot(); b != nil {
							app.Bots.StopSession(b.HomeSessionID)
						}
					}},
				}}
			}},
			core.Show{When: func() bool { return len(rows.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "bot-activity-feed", Style: core.Style{Gap: 6}, Children: []core.Node{
					core.EachFunc(rows.Get, func(r protocol.TimelineRow) string { return fmt.Sprintf("%d-%s", r.Sequence, r.Item.ID) }, state.EqualTimelineRow, func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(7, 9), CornerRadius: 7, BorderWidth: 1}, StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Line()} }, Children: []core.Node{
							theme.Icon(lucide.Wrench, 12, colors.Muted),
							core.Text{ContentFunc: func() string { return protocol.ToolLabel(item().Item.ToolName) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)},
							theme.ToolStatusMark(cx, func() protocol.TimelineItem { return item().Item }),
						}}
					}),
				}}
			}},
			core.Show{When: func() bool { return len(rows.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "bot-activity-empty", Style: core.Style{Padding: core.Symmetric(28, 12), AlignItems: core.AlignCenter}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsActivityEmpty(cx) }, Style: core.Style{FontSize: 13, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Muted)},
				}}
			}},
		},
	}
}

func botItemsTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	newTitle := core.NewSignal(cx, "")
	newStatus := core.NewSignal(cx, string(protocol.BotItemPlanned))

	groupSection := func(status protocol.BotItemStatus, labelFn func() string) core.Node {
		filtered := core.NewMemoFunc(cx, func() []protocol.BotItem {
			var out []protocol.BotItem
			for _, it := range app.Bots.Items.Get() {
				if it.Status == status {
					out = append(out, it)
				}
			}
			return out
		}, nil)
		return core.Show{
			When: func() bool { return len(filtered.Get()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Gap: 6},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return fmt.Sprintf("%s (%d)", labelFn(), len(filtered.Get())) },
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
							StyleFunc:   theme.Colored(colors.Muted),
						},
						core.EachFunc(filtered.Get, func(it protocol.BotItem) string { return it.ID }, state.EqualBotItem,
							func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
								return botItemCard(cx, app, item, status == protocol.BotItemNeedsYou)
							}),
					},
				}
			},
		}
	}

	return core.View{
		TestID: "bot-items-tab",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-item-new-title",
								Value:           newTitle.Get,
								OnChange:        newTitle.Set,
								PlaceholderFunc: func() string { return locales.BotsCreateItemPlaceholder(cx) },
							},
						},
					},
					motion.Select[string]{
						TestID:    "bot-item-new-status",
						LabelFunc: func() string { return locales.DaemonStatus(cx) },
						Value:     newStatus.Get,
						OnChange:  newStatus.Set,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: string(protocol.BotItemNeedsYou), Label: locales.BotsNeedsYou(cx)},
								{Value: string(protocol.BotItemInProgress), Label: locales.BotsInProgress(cx)},
								{Value: string(protocol.BotItemWaiting), Label: locales.BotsWaiting(cx)},
								{Value: string(protocol.BotItemPlanned), Label: locales.BotsPlanned(cx)},
							}
						},
					},
					motion.Action{
						TestID:   "bot-item-create-btn",
						TextFunc: func() string { return locales.BotsCreateItemAdd(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						Disabled: screens.Blank(newTitle),
						OnPress: func() {
							b := app.Bots.SelectedBot()
							title := strings.TrimSpace(newTitle.GetUntracked())
							if b == nil || title == "" {
								return
							}
							app.Bots.UpsertItem(protocol.BotItem{
								BotID:  b.ID,
								Title:  title,
								Status: protocol.BotItemStatus(newStatus.GetUntracked()),
							}, screens.TakeDraft(newTitle))
						},
					},
				},
			},
			groupSection(protocol.BotItemNeedsYou, func() string { return locales.BotsNeedsYou(cx) }),
			groupSection(protocol.BotItemInProgress, func() string { return locales.BotsInProgress(cx) }),
			groupSection(protocol.BotItemWaiting, func() string { return locales.BotsWaiting(cx) }),
			groupSection(protocol.BotItemPlanned, func() string { return locales.BotsPlanned(cx) }),
			groupSection(protocol.BotItemClosed, func() string { return locales.BotsClosed(cx) }),
		},
	}
}

func botItemCard(cx *core.Scope, app *state.AppState, item func() protocol.BotItem, showReplyBox bool) core.Node {
	colors := ui.ColorsOf(cx)
	it0 := item()
	replyVal := core.NewSignal(cx, "")
	handoffTarget := core.NewSignal(cx, "")

	otherBots := core.NewMemoFunc(cx, func() []protocol.Bot {
		curBotID := item().BotID
		var out []protocol.Bot
		for _, b := range app.Bots.SortedBots() {
			if b.ID != curBotID {
				out = append(out, b)
			}
		}
		return out
	}, nil)

	return core.View{
		TestID: "bot-item-" + it0.ID,
		Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							it := item()
							return fmt.Sprintf("#%d %s", it.Number, it.Title)
						},
						Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(140)},
						StyleFunc: theme.Colored(colors.Text),
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(otherBots.Get()) > 0 && item().Status != protocol.BotItemClosed },
								Then: func(cx *core.Scope) core.Node {
									return motion.Select[string]{
										TestID:    "bot-item-handoff-" + it0.ID,
										LabelFunc: func() string { return locales.BotsHandOffSelect(cx) },
										Value:     handoffTarget.Get,
										OnChange: func(targetID string) {
											if targetID == "" {
												return
											}
											handoffTarget.Set("")
											app.Bots.ReassignItem(it0.ID, "bot", targetID, "")
										},
										OptionsFunc: func() []ui.Option[string] {
											bots := otherBots.Get()
											opts := make([]ui.Option[string], 0, len(bots)+1)
											opts = append(opts, ui.Option[string]{Value: "", Label: locales.BotsHandOffSelect(cx)})
											for _, ob := range bots {
												opts = append(opts, ui.Option[string]{Value: ob.ID, Label: "@" + ob.Handle})
											}
											return opts
										},
									}
								},
							},
							motion.Action{
								TestID:   "bot-item-reassign-owner-" + it0.ID,
								TextFunc: func() string { return locales.BotsReassignOwner(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.ReassignItem(it0.ID, "owner", "", "") },
							},
							core.Show{
								When: func() bool { return item().Status != protocol.BotItemClosed },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "bot-item-close-" + it0.ID,
										TextFunc: func() string { return locales.BotsCloseItem(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress: func() {
											cp := item()
											cp.Status = protocol.BotItemClosed
											app.Bots.UpsertItem(cp, nil)
										},
									}
								},
							},
							motion.IconButton{
								TestID:    "bot-item-delete-" + it0.ID,
								Icon:      lucide.Trash,
								LabelFunc: func() string { return locales.ActionDelete(cx) },
								OnPress:   func() { app.Bots.DeleteItem(it0.ID) },
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(item().WaitReason) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return locales.BotsWaiting(cx) + ": " + item().WaitReason },
						Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium},
						StyleFunc:   theme.Colored(colors.Accent),
					}
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(item().Summary) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return item().Summary },
						Style:       core.Style{FontSize: 12.5},
						StyleFunc:   theme.Colored(colors.Muted),
					}
				},
			},
			core.Show{
				When: func() bool { return len(item().Comments) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4, Padding: core.Edges{Left: 8}, Borders: core.Edges{Left: 2}},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
						},
						Children: []core.Node{
							core.EachFunc(func() []protocol.BotItemComment { return item().Comments }, func(c protocol.BotItemComment) string { return c.ID }, state.EqualBotItemComment,
								func(cx *core.Scope, ci func() protocol.BotItemComment, _ func() int) core.Node {
									c := ci()
									return core.Text{
										Content:   fmt.Sprintf("%s: %s", c.AuthorName, c.Body),
										Style:     core.Style{FontSize: 12},
										StyleFunc: theme.Colored(colors.Muted),
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return len(item().SuggestedReplies) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							core.Each(func() []string { return item().SuggestedReplies }, func(s string) string { return s },
								func(cx *core.Scope, opt func() string, idx func() int) core.Node {
									return motion.Action{
										TestID:   fmt.Sprintf("bot-item-reply-chip-%s-%d", it0.ID, idx()),
										TextFunc: opt,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.Bots.ReplyItem(it0.ID, opt()) },
									}
								}),
						},
					}
				},
			},
			motion.Reveal{
				When: func() bool { return showReplyBox },
				Then: func(cx *core.Scope) core.Node {
					sendReply := func() {
						txt := strings.TrimSpace(replyVal.GetUntracked())
						if txt == "" {
							return
						}
						app.Bots.ReplyItem(it0.ID, txt)
						replyVal.Set("")
					}
					app.ReturnUnsent(cx, func() string { return state.UnsentToItem(it0.ID) }, replyVal, nil)
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-item-reply-input-" + it0.ID,
										Value:           replyVal.Get,
										OnChange:        replyVal.Set,
										OnSubmit:        func(string) { sendReply() },
										PlaceholderFunc: func() string { return locales.BotsReplyPlaceholder(cx) },
									},
								},
							},
							motion.Action{
								TestID:   "bot-item-reply-send-" + it0.ID,
								TextFunc: func() string { return locales.BotsSendReply(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: screens.Blank(replyVal),
								OnPress:  sendReply,
							},
						},
					}
				},
			},
		},
	}
}

// botMemoryEdits is what is written on a bot's memory tab and not saved yet, which waits there while another tab shows.
type botMemoryEdits struct {
	soul, memory, topicSlug, topicBody, skillSlug, skillBody *core.Signal[string]
}

func newBotMemoryEdits(cx *core.Scope, app *state.AppState) botMemoryEdits {
	text := func() *core.Signal[string] { return core.NewSignal(cx, "") }
	e := botMemoryEdits{topicSlug: text(), topicBody: text(), skillSlug: text(), skillBody: text()}
	e.soul, e.memory = screens.BotMemoryDrafts(cx, func() *protocol.BotMemorySnapshot { return app.Bots.MemoryOf(app.Bots.SelectedBotID.Get()) })
	return e
}

func botMemoryTab(cx *core.Scope, app *state.AppState, edits botMemoryEdits) core.Node {
	colors := ui.ColorsOf(cx)
	saved := func() *protocol.BotMemorySnapshot { return app.Bots.MemoryOf(app.Bots.SelectedBotID.Get()) }
	soulDraft, memDraft := edits.soul, edits.memory
	topicSlug, topicBody, skillSlug, skillBody := edits.topicSlug, edits.topicBody, edits.skillSlug, edits.skillBody

	return core.View{
		TestID: "bot-memory-tab",
		Style:  core.Style{Gap: 16},
		Children: []core.Node{
			// Disk folder path indicator.
			core.Show{
				When: func() bool {
					s := saved()
					return s != nil && s.Dir != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Text{
								TestID: "bot-memory-dir",
								ContentFunc: func() string {
									if s := saved(); s != nil {
										return locales.BotsFolderLabel(cx) + ": " + s.Dir
									}
									return ""
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc: theme.Colored(colors.Faint),
							},
							motion.IconButton{
								Icon:      lucide.Copy,
								Size:      22,
								LabelFunc: func() string { return locales.ActionCopy(cx) },
								OnPress: func() {
									if s := saved(); s != nil && s.Dir != "" {
										cx.SetClipboard(s.Dir)
									}
								},
							},
						},
					}
				},
			},

			// Soul editor
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsSoulTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
							motion.Action{
								TestID:   "bot-soul-save-btn",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return saved() == nil },
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.SaveSoul(b.ID, soulDraft.GetUntracked())
									}
								},
							},
						},
					},
					motion.Input{
						TestID:    "bot-soul-editor",
						LabelFunc: func() string { return locales.BotsSoulTitle(cx) },
						Value:     soulDraft.Get,
						OnChange:  soulDraft.Set,
						Disabled:  func() bool { return saved() == nil },
						Multiline: true,
						Style:     core.Style{Height: core.Pt(140), FontFamily: ui.Mono},
					},
				},
			},

			// Memory editor + Upkeep + Undo
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsMemoryTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-memory-upkeep-btn",
										TextFunc: func() string { return locales.BotsMemoryUpkeep(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Busy:     app.Bots.UpkeepBusy.Get,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil {
												app.Bots.RunMemoryUpkeep(b.ID)
											}
										},
									},
									core.Show{
										When: func() bool {
											s := saved()
											return s != nil && s.CanUndoMemory
										},
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{
												TestID:   "bot-memory-undo-btn",
												TextFunc: func() string { return locales.BotsMemoryUndo(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.UndoMemory(b.ID)
													}
												},
											}
										},
									},
									motion.Action{
										TestID:   "bot-memory-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return saved() == nil },
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil {
												app.Bots.SaveMemory(b.ID, memDraft.GetUntracked())
											}
										},
									},
								},
							},
						},
					},
					motion.Input{
						TestID:    "bot-memory-editor",
						LabelFunc: func() string { return locales.BotsMemoryTitle(cx) },
						Value:     memDraft.Get,
						OnChange:  memDraft.Set,
						Disabled:  func() bool { return saved() == nil },
						Multiline: true,
						Style:     core.Style{Height: core.Pt(130), FontFamily: ui.Mono},
					},
					core.Show{
						When: func() bool {
							s := saved()
							return s != nil && strings.TrimSpace(s.LastMemoryDiff) != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID: "bot-memory-diff",
								ContentFunc: func() string {
									if s := saved(); s != nil {
										return s.LastMemoryDiff
									}
									return ""
								},
								Style:     core.Style{FontSize: 11.5},
								StyleFunc: theme.Colored(colors.Faint),
							}
						},
					},
				},
			},

			// Topics CRUD
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsTopicsTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{
						When: func() bool {
							s := saved()
							return s != nil && len(s.Topics) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.Each(func() []protocol.BotMemoryTopic {
										if s := saved(); s != nil {
											return s.Topics
										}
										return nil
									}, func(t protocol.BotMemoryTopic) string { return t.Slug },
										func(cx *core.Scope, item func() protocol.BotMemoryTopic, _ func() int) core.Node {
											t0 := item()
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													motion.Button{
														TestID:    "bot-topic-edit-" + t0.Slug,
														LabelFunc: func() string { return "memory/" + item().Slug + ".md" },
														OnPress: func(core.PressEvent) {
															cur := item()
															topicSlug.Set(cur.Slug)
															topicBody.Set(cur.Content)
														},
														Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return "memory/" + item().Slug + ".md" }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Text)},
															core.Text{ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) }, MaxLines: 2, Style: core.Style{FontSize: 12, Width: core.Pct(100)}, StyleFunc: theme.Colored(colors.Muted)},
														},
													},
													motion.IconButton{
														TestID:    "bot-topic-delete-" + t0.Slug,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil {
																app.Bots.SaveTopic(b.ID, item().Slug, "", nil)
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160), FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Input{TestID: "bot-topic-slug", Value: topicSlug.Get, OnChange: topicSlug.Set, PlaceholderFunc: func() string { return locales.BotsTopicSlugPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-topic-content",
										Value:           topicBody.Get,
										OnChange:        topicBody.Set,
										Multiline:       true,
										Style:           core.Style{MinHeight: core.Pt(64), MaxHeight: core.Pt(220)},
										PlaceholderFunc: func() string { return locales.BotsTopicContentPlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-topic-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Disabled: screens.Blank(topicSlug, topicBody),
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(topicSlug.GetUntracked()) != "" {
												slug, body := topicSlug.GetUntracked(), topicBody.GetUntracked()
												app.Bots.SaveTopic(b.ID, slug, body, screens.TakeDraft(topicSlug, topicBody))
											}
										},
									},
								},
							},
						},
					},
				},
			},

			// Skills CRUD
			core.View{
				TestID: "bot-skills-list",
				Style:  core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsSkillsTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{
						When: func() bool {
							s := saved()
							return s != nil && len(s.Skills) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.Each(func() []protocol.BotSkillFile {
										if s := saved(); s != nil {
											return s.Skills
										}
										return nil
									}, func(sk protocol.BotSkillFile) string { return sk.Slug },
										func(cx *core.Scope, item func() protocol.BotSkillFile, _ func() int) core.Node {
											sk0 := item()
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													motion.Button{
														TestID:    "bot-skill-edit-" + sk0.Slug,
														LabelFunc: func() string { return "skills/" + item().Slug + "/SKILL.md" },
														OnPress: func(core.PressEvent) {
															cur := item()
															skillSlug.Set(cur.Slug)
															skillBody.Set(cur.Content)
														},
														Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return "skills/" + item().Slug + "/SKILL.md" }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Text)},
															core.Text{ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) }, MaxLines: 2, Style: core.Style{FontSize: 12, Width: core.Pct(100)}, StyleFunc: theme.Colored(colors.Muted)},
														},
													},
													motion.IconButton{
														TestID:    "bot-skill-delete-" + sk0.Slug,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil {
																app.Bots.SaveSkill(b.ID, item().Slug, "", nil)
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160), FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Input{TestID: "bot-skill-slug", Value: skillSlug.Get, OnChange: skillSlug.Set, PlaceholderFunc: func() string { return locales.BotsSkillSlugPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-skill-content",
										Value:           skillBody.Get,
										OnChange:        skillBody.Set,
										Multiline:       true,
										Style:           core.Style{MinHeight: core.Pt(64), MaxHeight: core.Pt(220)},
										PlaceholderFunc: func() string { return locales.BotsSkillContentPlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-skill-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Disabled: screens.Blank(skillSlug, skillBody),
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(skillSlug.GetUntracked()) != "" {
												slug, body := skillSlug.GetUntracked(), skillBody.GetUntracked()
												app.Bots.SaveSkill(b.ID, slug, body, screens.TakeDraft(skillSlug, skillBody))
											}
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func botAccessTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	connKind := core.NewSignal(cx, string(protocol.BotConnectorSlack))
	connTarget := core.NewSignal(cx, "")
	login := screens.NewChatLogin(cx)
	accessSource := core.NewSignal(cx, string(protocol.BotConnectorSlack))
	accessPrincipal := core.NewSignal(cx, "")
	accessName := core.NewSignal(cx, "")

	return core.View{
		TestID: "bot-access-tab",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			screens.BotProfileSection(cx, app),

			// Connectors
			core.View{
				Style: core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsConnectorsTitle(cx) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							motion.Select[string]{
								TestID:    "bot-connector-kind",
								LabelFunc: func() string { return locales.BotsConnectorsTitle(cx) },
								Value:     connKind.Get,
								OnChange:  connKind.Set,
								Options:   screens.ConnectorKindsOf(cx, app),
							},
							screens.ChatLoginFields(app, connKind, login, core.Style{FlexGrow: 1, MinWidth: core.Pt(160)}),
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{TestID: "bot-connector-target", Value: connTarget.Get, OnChange: connTarget.Set, PlaceholderFunc: func() string { return screens.ConnectorTargetHint(cx, connKind.Get()) }},
								},
							},
							motion.Action{
								TestID:   "bot-connector-add-btn",
								TextFunc: func() string { return locales.BotsConnectorAdd(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return login.Missing(connKind.Get()) },
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.UpsertConnector(login.Fill(protocol.BotConnector{
											BotID:         b.ID,
											Kind:          protocol.BotConnectorKind(connKind.GetUntracked()),
											Enabled:       true,
											ChannelOrRepo: strings.TrimSpace(connTarget.GetUntracked()),
										}), login.Take(connTarget))
									}
								},
							},
						},
					},
					screens.ChatScan(app, connKind, connTarget, login, func() { connTarget.Set("") }, func(id string, text func() string, press func()) core.Node {
						return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{motion.Action{TestID: id, TextFunc: text, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: press}}}
					}),
					screens.ChatAppNeeds(cx, connKind, theme.Colored(colors.Muted)),
					core.Show{
						When: func() bool { return app.Bots.RotatedWebhookSecret.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-rotated-secret-banner",
								Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.Text{ContentFunc: func() string { return locales.BotsConnectorNewSecret(cx) }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Accent)},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
													motion.Action{
														TestID:   "bot-secret-copy-btn",
														TextFunc: func() string { return locales.BotsCopySecret(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress:  func() { cx.SetClipboard(app.Bots.RotatedWebhookSecret.GetUntracked()) },
													},
													motion.Action{
														TestID:   "bot-secret-dismiss-btn",
														TextFunc: func() string { return locales.BotsDismissBanner(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.Bots.RotatedWebhookSecret.Set("") },
													},
												},
											},
										},
									},
									core.Text{ContentFunc: app.Bots.RotatedWebhookSecret.Get, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
								},
							}
						},
					},
					core.EachFunc(app.Bots.Connectors.Get, func(c protocol.BotConnector) string { return c.ID }, state.EqualBotConnector,
						func(cx *core.Scope, item func() protocol.BotConnector, _ func() int) core.Node {
							c0 := item()
							connChecked, connPressed, connFailed := screens.PressedSwitch(cx, func() bool { return item().Enabled })
							return core.View{
								TestID: "bot-connector-row-" + c0.ID,
								Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(160)},
												Children: []core.Node{
													motion.Badge{
														TextFunc: func() string { return strings.ToUpper(string(item().Kind)) },
													},
													core.Text{
														ContentFunc: func() string {
															handle := ""
															if b := app.Bots.SelectedBot(); b != nil {
																handle = b.Handle
															}
															return screens.LocalizedConnectorHint(cx, item(), handle)
														},
														Style:     core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: theme.Colored(colors.Text),
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool { return item().WebhookURL != "" },
														Then: func(cx *core.Scope) core.Node {
															return motion.Action{
																TestID:   "bot-connector-rotate-" + c0.ID,
																TextFunc: func() string { return locales.BotsConnectorRotateKey(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	c := item()
																	app.Bots.RotateConnectorKey(c.BotID, c.ID)
																},
															}
														},
													},
													motion.Switch{
														TestID:    "bot-connector-enabled-" + c0.ID,
														LabelFunc: func() string { return strings.ToUpper(string(item().Kind)) + " " + locales.ProviderEnabled(cx) },
														Checked:   connChecked,
														OnChange: func(v bool) {
															cp := item()
															cp.Enabled = v
															connPressed(v)
															app.Bots.UpsertConnector(cp, connFailed)
														},
													},
													motion.IconButton{
														TestID:    "bot-connector-delete-" + c0.ID,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															c := item()
															app.Bots.DeleteConnector(c.BotID, c.ID)
														},
													},
												},
											},
										},
									},
									screens.ChatConnectorState(cx, app, item, connectorAction),
									screens.ConnectorChats(cx, app, item, core.Style{Width: core.Pct(100)}, connectorAction),
									core.Show{
										When: func() bool { return item().WebhookURL != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(4, 8), CornerRadius: 6, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Surface()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															c := item()
															if c.WebhookKeyHint != "" {
																return c.WebhookURL + " · " + c.WebhookKeyHint
															}
															return c.WebhookURL
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: theme.Colored(colors.Faint),
													},
													motion.Action{
														TestID:   "bot-connector-copy-url-" + c0.ID,
														Icon:     lucide.Copy,
														TextFunc: func() string { return locales.BotsCopyUrl(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { cx.SetClipboard(item().WebhookURL) },
													},
												},
											}
										},
									},
								},
							}
						}),
				},
			},

			// Who Can Ask
			core.View{
				TestID: "bot-who-can-ask-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsWhoCanAskTitle(cx) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
							motion.Action{
								TestID:   "bot-keep-only-me-btn",
								TextFunc: func() string { return locales.BotsKeepOnlyMe(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.KeepOnlyMe(b.ID)
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Select[string]{
										TestID:    "bot-access-source",
										LabelFunc: func() string { return locales.BotsConnectorsTitle(cx) },
										Value:     accessSource.Get,
										OnChange:  accessSource.Set,
										Options:   screens.AccessSourcesOf(cx, app),
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
								Children: []core.Node{
									motion.Input{TestID: "bot-access-principal", Value: accessPrincipal.Get, OnChange: accessPrincipal.Set, PlaceholderFunc: func() string { return locales.BotsAccessPrincipalPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(120)},
								Children: []core.Node{
									motion.Input{TestID: "bot-access-name", Value: accessName.Get, OnChange: accessName.Set, PlaceholderFunc: func() string { return locales.BotsAccessNamePlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-access-add-btn",
										TextFunc: func() string { return locales.BotsWhoCanAskAdd(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: screens.Blank(accessPrincipal),
										OnPress: func() {
											b := app.Bots.SelectedBot()
											p := strings.TrimSpace(accessPrincipal.GetUntracked())
											if b == nil || p == "" {
												return
											}
											app.Bots.AddAccessRule(protocol.BotAccessRule{
												BotID:       b.ID,
												Source:      protocol.BotConnectorKind(accessSource.GetUntracked()),
												Principal:   p,
												DisplayName: strings.TrimSpace(accessName.GetUntracked()),
											}, screens.TakeDraft(accessPrincipal, accessName))
										},
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return len(app.Bots.AccessRules.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "bot-who-can-ask-empty",
								ContentFunc: func() string { return locales.BotsWhoCanAskEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.EachFunc(app.Bots.AccessRules.Get, func(r protocol.BotAccessRule) string { return r.ID }, state.EqualBotAccessRule,
										func(cx *core.Scope, item func() protocol.BotAccessRule, _ func() int) core.Node {
											r := item()
											return core.View{
												TestID: "bot-access-rule-" + r.ID,
												Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															r := item()
															if strings.TrimSpace(r.DisplayName) != "" {
																return fmt.Sprintf("%s · %s (%s)", r.Source, r.Principal, r.DisplayName)
															}
															return fmt.Sprintf("%s · %s", r.Source, r.Principal)
														},
														Style:     core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: theme.Colored(colors.Text),
													},
													screens.PersonSwitches(cx, app, item, nil),
													motion.IconButton{
														TestID:    "bot-access-rule-delete-" + r.ID,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															r := item()
															app.Bots.RemoveAccessRule(r.BotID, r.ID)
														},
													},
												},
											}
										}),
								},
							}
						},
					},
				},
			},
		},
	}
}

func connectorAction(id string, text func() string, press func()) core.Node {
	return motion.Action{TestID: id, TextFunc: text, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: press}
}
