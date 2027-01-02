package screens

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"

	// Kanban boards that dispatch work (Alma's boards with session chats): the Fleet board's columns hold the current board's cards first and the workspaces not started from one of them after. A card dragged onto In progress, or started, gets its own worktree and session; its finished session puts it in review with its last words, where it is sent back or accepted. Arrow buttons move cards and workspaces for keyboard and touch.
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
)

// FleetBoardColumn is one column of the Fleet board.
type FleetBoardColumn struct {
	Status protocol.WorkspaceBoardStatus
	Label  func() string
}

func FleetBoardColumns(cx *core.Scope) []FleetBoardColumn {
	return []FleetBoardColumn{
		{protocol.BoardTodo, func() string { return locales.BoardTodo(cx) }},
		{protocol.BoardInProgress, func() string { return locales.BoardInProgress(cx) }},
		{protocol.BoardInReview, func() string { return locales.BoardInReview(cx) }},
		{protocol.BoardDone, func() string { return locales.BoardDone(cx) }},
	}
}

// fleetKanbanBoard renders the board header, the compact column switcher and the four columns as drop targets.
func fleetKanbanBoard(cx *core.Scope, app *state.AppState, listFn func() []fleetWorkspace, statsFn func() map[string]fleetWSStats, isCompact func() bool) core.Node {
	boards := app.Boards
	columns := FleetBoardColumns(cx)

	// Load the shown project's boards whenever the Kanban view opens on a project.
	cx.Effect(func() {
		if app.ActiveNav.Get() == state.NavFleet && app.FleetViewMode.Get() == "kanban" && boards.CurrentProjectID() != "" {
			cx.Untrack(boards.Refresh)
		}
	})

	// boardCardIDs are the current board's cards; workspaces started for them show as those cards.
	boardCardIDs := core.NewMemoFunc(cx, func() map[string]bool {
		out := map[string]bool{}
		if bd, ok := boards.Current(); ok {
			for _, c := range boards.Cards(bd.ID) {
				out[c.ID] = true
			}
		}
		return out
	}, maps.Equal)

	// Partition non-card workspaces into all four columns in a single O(N) pass using pre-aggregated session stats.
	columnWorkspaces := core.NewMemoFunc(cx, func() [4][]fleetWorkspace {
		ids := boardCardIDs.Get()
		stats := statsFn()
		all := listFn()
		var grouped [4][]fleetWorkspace
		var counts [4]int
		var slots []uint8
		if len(all) > 0 {
			slots = make([]uint8, len(all))
			for i := range all {
				fw := all[i]
				if fw.HostID == "" && ids[fw.Workspace.BoardCardID] {
					slots[i] = 255
					continue
				}
				var idx uint8
				switch effectiveFleetBoardStatus(app, fw, stats[fw.Key()]) {
				case protocol.BoardInProgress:
					idx = 1
				case protocol.BoardInReview:
					idx = 2
				case protocol.BoardDone:
					idx = 3
				default:
					idx = 0
				}
				slots[i] = idx
				counts[idx]++
			}
			for k := range counts {
				if counts[k] > 0 {
					grouped[k] = make([]fleetWorkspace, 0, counts[k])
				}
			}
			for i := range all {
				if s := slots[i]; s < 4 {
					grouped[s] = append(grouped[s], all[i])
				}
			}
		}
		return grouped
	}, func(a, b [4][]fleetWorkspace) bool {
		for i := range 4 {
			if !fleetWorkspacesListEqual(a[i], b[i]) {
				return false
			}
		}
		return true
	})

	colNodes := make([]core.Node, 0, len(columns))
	for idx, col := range columns {
		c, colIdx := col, idx
		cards := core.NewMemoFunc(cx, func() []protocol.BoardCard {
			return boards.ColumnCards(c.Status)
		}, func(a, b []protocol.BoardCard) bool {
			return slices.EqualFunc(a, b, state.EqualBoardCard)
		}).Get
		items := core.NewMemoFunc(cx, func() []fleetWorkspace {
			return columnWorkspaces.Get()[colIdx]
		}, fleetWorkspacesListEqual).Get
		var prev, next protocol.WorkspaceBoardStatus
		if colIdx > 0 {
			prev = columns[colIdx-1].Status
		}
		if colIdx < len(columns)-1 {
			next = columns[colIdx+1].Status
		}
		colNodes = append(colNodes, fleetBoardColumnView(cx, app, c, cards, items, statsFn, prev, next, isCompact))
	}

	return core.View{
		Style: core.Style{Gap: 10},
		Children: []core.Node{
			FleetBoardHeader(cx, app),
			core.Show{
				When: isCompact,
				Then: func(cx *core.Scope) core.Node { return fleetBoardColumnSwitcher(cx, app, columns) },
			},
			dragdrop.Area{Children: []core.Node{
				core.View{
					TestID:   "fleet-kanban-board",
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10, AlignItems: core.AlignStart},
					Children: colNodes,
				},
			}},
		},
	}
}

// fleetBoardColumnView is one column: a drop target for cards and workspaces, its cards, its workspaces and, in To do, the Add card form.
func fleetBoardColumnView(cx *core.Scope, app *state.AppState, c FleetBoardColumn, cards func() []protocol.BoardCard, items func() []fleetWorkspace, statsFn func() map[string]fleetWSStats, prev, next protocol.WorkspaceBoardStatus, isCompact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	hover := core.NewSignal(cx, false)
	adding := core.NewSignal(cx, false)
	return core.Show{
		// A compact window shows the one column its switcher picks.
		When: func() bool { return !isCompact() || app.Boards.Column.Get() == c.Status },
		Then: func(cx *core.Scope) core.Node {
			return dragdrop.Target{
				Accept: func(data any) bool {
					switch v := data.(type) {
					case protocol.BoardCard:
						return v.Status != c.Status
					case fleetWorkspace:
						return !v.Offline && effectiveFleetBoardStatus(app, v, statsFn()[v.Key()]) != c.Status
					}
					return false
				},
				OnEnter: func(dragdrop.Event) { hover.Set(true) },
				OnLeave: func(dragdrop.Event) { hover.Set(false) },
				OnDrop: func(ev dragdrop.Event) {
					switch v := ev.Data.(type) {
					case protocol.BoardCard:
						app.Boards.Move(v, c.Status)
					case fleetWorkspace:
						app.SetHostWorkspaceBoardStatus(v.HostID, v.Workspace.ID, c.Status)
					}
				},
				View: core.View{
					TestID: "kanban-col-" + string(c.Status),
					Style:  core.Style{Gap: 8},
					StyleFunc: func() core.Style {
						border := colors.Line()
						if hover.Get() {
							border = colors.Accent()
						}
						if isCompact() {
							return core.Style{Width: core.Pct(100), MinWidth: core.Pt(0)}
						}
						return core.Style{Padding: core.All(10), CornerRadius: 10, BorderWidth: 1, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(220), Background: colors.Inset(), BorderColor: border}
					},
					Children: []core.Node{
						core.View{
							// Every column's header is as tall as To do's, whose Add card button would otherwise push its cards below the other columns'.
							TestID: "kanban-col-header-" + string(c.Status),
							Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6, MinHeight: core.Pt(22)},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
									Children: []core.Node{
										core.View{
											Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 999},
											StyleFunc: func() core.Style { return core.Style{Background: boardStatusColor(cx, c.Status)} },
										},
										theme.Textf(c.Label, 12.5, ui.Semibold, colors.Text),
										theme.Textf(func() string { return strconv.Itoa(len(cards()) + len(items())) }, 11.5, ui.Medium, colors.Muted),
									},
								},
								core.Show{
									When: func() bool {
										_, ok := app.Boards.Current()
										return c.Status == protocol.BoardTodo && ok && !adding.Get()
									},
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID:    "board-add-card",
											Icon:      lucide.Plus,
											Size:      22,
											LabelFunc: func() string { return locales.BoardAddCard(cx) },
											OnPress:   func() { adding.Set(true) },
										}
									},
								},
							},
						},
						motion.Reveal{
							When: adding.Get,
							Then: func(cx *core.Scope) core.Node {
								return BoardCardForm(cx, app, protocol.BoardCard{}, app.Boards.AddCard, func() { adding.Set(false) })
							},
						},
						core.EachFunc(cards, func(card protocol.BoardCard) string { return card.ID }, state.EqualBoardCard,
							func(cx *core.Scope, item func() protocol.BoardCard, _ func() int) core.Node {
								return BoardCardView(cx, app, item, prev, next)
							}),
						core.EachFunc(items, func(fw fleetWorkspace) string { return fw.Key() }, equalFleetWorkspace,
							func(cx *core.Scope, item func() fleetWorkspace, _ func() int) core.Node {
								key := core.Untracked(cx, item).Key()
								stats := core.NewMemo(cx, func() fleetWSStats { return statsFn()[key] })
								return fleetWorkspaceKanbanCard(cx, app, item, stats.Get, prev, next)
							}),
					},
				},
			}
		},
	}
}

// FleetBoardHeader picks the project and board, and holds auto-run with its concurrency and the board settings.
func FleetBoardHeader(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	boards := app.Boards
	settingsOpen := core.NewSignal(cx, false)
	compact := compactMemo(cx)
	hasBoard := func() bool { _, ok := boards.Current(); return ok }
	current := func() protocol.Board { bd, _ := boards.Current(); return bd }
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				TestID: "board-header",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					motion.Select[string]{
						TestID: "board-project",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, p := range app.Projects.Get() {
								out = append(out, ui.Option[string]{Value: p.ID, Label: p.Name})
							}
							return out
						},
						Value: boards.CurrentProjectID,
						OnChange: func(id string) {
							boards.ProjectID.Set(id)
							boards.BoardID.Set("")
							boards.Load(id)
						},
						LabelFunc: func() string { return locales.BoardProject(cx) },
						Style:     core.Style{MinWidth: core.Pt(160)},
					},
					core.Show{
						When: func() bool { return len(boards.Boards(boards.CurrentProjectID())) > 1 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[string]{
								TestID: "board-select",
								OptionsFunc: func() []ui.Option[string] {
									var out []ui.Option[string]
									for _, bd := range boards.Boards(boards.CurrentProjectID()) {
										out = append(out, ui.Option[string]{Value: bd.ID, Label: bd.Name})
									}
									return out
								},
								Value:     func() string { return current().ID },
								OnChange:  boards.BoardID.Set,
								LabelFunc: func() string { return locales.BoardSelect(cx) },
								Style:     core.Style{MinWidth: core.Pt(120)},
							}
						},
					},
					core.Show{
						When: hasBoard,
						Then: func(cx *core.Scope) core.Node {
							return motion.IconButton{
								TestID:    "board-new",
								Icon:      lucide.SquarePlus,
								Size:      26,
								LabelFunc: func() string { return locales.BoardNew(cx) },
								OnPress: func() {
									n := len(core.Untracked(cx, func() []protocol.Board { return boards.Boards(boards.CurrentProjectID()) }))
									boards.NewBoard(fmt.Sprintf("%s %d", locales.BoardSelect(cx), n+1))
								},
							}
						},
					},
					core.Show{
						When: func() bool { return current().Project != nil },
						Then: func(cx *core.Scope) core.Node { return boardProjectLink(cx, app, current) },
					},
					core.Show{
						When: func() bool { return current().Issues != nil },
						Then: func(cx *core.Scope) core.Node {
							syncing := core.NewSignal(cx, false)
							return motion.IconButton{TestID: "board-issues-sync", Icon: lucide.CircleDot, Size: 26, Disabled: syncing.Get, LabelFunc: func() string { return locales.BoardIssuesSync(cx) }, OnPress: func() {
								syncing.Set(true)
								app.Boards.SyncIssues(core.Untracked(cx, current).ID, func() { syncing.Set(false) })
							}}
						},
					},
					core.Show{
						When: hasBoard,
						Then: func(cx *core.Scope) core.Node {
							autoRun, autoRunPressed, autoRunFailed := PressedSwitch(cx, func() bool { return current().AutoRun.Enabled })
							// A press on one board says nothing about the next one shown.
							boardID := core.NewMemo(cx, func() string { return current().ID })
							cx.Effect(func() {
								boardID.Get()
								cx.Untrack(autoRunFailed)
							})
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexGrow: 1},
								StyleFunc: func() core.Style {
									if compact.Get() {
										return core.Style{JustifyContent: core.JustifySpaceBetween}
									}
									return core.Style{JustifyContent: core.JustifyEnd}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											motion.Switch{
												TestID:  "board-autorun",
												Checked: autoRun,
												OnChange: func(on bool) {
													autoRunPressed(on)
													boards.SetAutoRun(on, current().AutoRun.EffectiveConcurrency(), autoRunFailed)
												},
												LabelFunc: func() string { return locales.BoardAutoRun(cx) },
												Size:      ui.SizeSmall,
											},
											theme.Textf(func() string { return locales.BoardAutoRun(cx) }, 12.5, ui.Medium, colors.Text),
											core.Show{When: func() bool { return autoRun() && current().AutoRun.PausedUntil != nil }, Then: func(cx *core.Scope) core.Node {
												return core.Text{TestID: "board-paused", ContentFunc: func() string {
													if until := current().AutoRun.PausedUntil; until != nil {
														return locales.BoardPausedUntil(cx, until.Local().Format("15:04"))
													}
													return ""
												}, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}
											}},
											core.Show{When: func() bool {
												run := current().AutoRun
												return autoRun() && run.PausedUntil == nil && !run.Stopped && run.BudgetUntil != nil
											}, Then: func(cx *core.Scope) core.Node {
												return core.Text{TestID: "board-budget", ContentFunc: func() string {
													if until := current().AutoRun.BudgetUntil; until != nil {
														return locales.BoardBudgetUntil(cx, until.Local().Format("15:04"))
													}
													return ""
												}, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: theme.StatusWarning(cx.Dark())} }}
											}},
											core.Show{When: func() bool {
												run := current().AutoRun
												return autoRun() && run.PausedUntil == nil && !run.Stopped && run.BudgetUntil == nil && run.ReviewFull
											}, Then: func(cx *core.Scope) core.Node {
												return core.Text{TestID: "board-review-full", ContentFunc: func() string { return locales.BoardReviewFull(cx) }, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: theme.StatusWarning(cx.Dark())} }}
											}},
											core.Show{When: func() bool { return autoRun() && current().AutoRun.PausedUntil == nil && current().AutoRun.Stopped }, Then: func(cx *core.Scope) core.Node {
												return core.Text{TestID: "board-stopped", ContentFunc: func() string { return locales.BoardStopped(cx) }, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Danger)}
											}},
										},
									},
									// How many run at once says nothing until some do, and a narrow row has no room to say what the number is.
									core.Show{When: func() bool { return !compact.Get() || autoRun() }, Then: func(cx *core.Scope) core.Node {
										return ui.NumberInput{
											TestID:    "board-concurrency",
											Value:     func() float64 { return float64(current().AutoRun.EffectiveConcurrency()) },
											OnChange:  func(v float64) { boards.SetAutoRun(autoRun(), int(v), nil) },
											Min:       protocol.MinBoardAutoRunConcurrency,
											Max:       protocol.MaxBoardAutoRunConcurrency,
											Step:      1,
											LabelFunc: func() string { return locales.BoardConcurrency(cx) },
											Style:     core.Style{Width: core.Pt(96)},
										}
									}},
									motion.IconButton{
										TestID:    "board-settings",
										Icon:      lucide.Settings2,
										Size:      26,
										LabelFunc: func() string { return locales.BoardSettings(cx) },
										OnPress:   func() { settingsOpen.Set(!settingsOpen.GetUntracked()) },
									},
								},
							}
						},
					},
				},
			},
			boardSyncError(cx, "board-project-error", func() string {
				if p := current().Project; p != nil && p.Error != "" {
					return locales.BoardGithubProjectFailed(cx, state.SyncFailure(cx, p.Cause, p.Error))
				}
				return ""
			}),
			boardSyncError(cx, "board-issues-error", func() string {
				if i := current().Issues; i != nil && i.Error != "" {
					return locales.BoardIssuesFailed(cx, state.SyncFailure(cx, i.Cause, i.Error))
				}
				return ""
			}),
			core.Show{
				When: func() bool { i := current().Issues; return i != nil && i.More },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "board-issues-more", ContentFunc: func() string { return locales.BoardIssuesMore(cx) }, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Muted)}
				},
			},
			motion.Reveal{
				When: func() bool { return settingsOpen.Get() && hasBoard() },
				Then: func(cx *core.Scope) core.Node {
					id := core.NewMemo(cx, func() string { return current().ID })
					return PerSelection(id.Get, func(cx *core.Scope) core.Node {
						return boardSettingsPanel(cx, app, current(), func() { settingsOpen.Set(false) })
					})
				},
			},
		},
	}
}

// boardSyncError is a line that says why a sync of the board failed, while text has something to say.
func boardSyncError(cx *core.Scope, id string, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return text() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 4},
				Children: []core.Node{
					theme.Icon(lucide.CircleAlert, 12, colors.Danger),
					core.Text{TestID: id, ContentFunc: text, Style: core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Danger)},
				},
			}
		},
	}
}

// boardIssuesPicker chooses whether the board follows the issues of its repository, which of them, and whether it may change them.
func boardIssuesPicker(cx *core.Scope, follow, write *core.Signal[bool], label *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	row := func(id string, on *core.Signal[bool], text func() string) core.Node {
		flips := &core.Ref{}
		return core.View{
			LabelFor: flips,
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				motion.Switch{Ref: flips, TestID: id, Checked: on.Get, OnChange: on.Set, LabelFunc: text, Size: ui.SizeSmall},
				core.Text{ContentFunc: text, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
			},
		}
	}
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			row("board-issues", follow, func() string { return locales.BoardIssues(cx) }),
			core.Show{
				When: follow.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 8, Padding: core.Edges{Left: 20}},
						Children: []core.Node{
							motion.Input{TestID: "board-issues-label", Value: label.Get, OnChange: label.Set, LabelFunc: func() string { return locales.BoardIssuesLabel(cx) }, PlaceholderFunc: func() string { return locales.BoardIssuesLabel(cx) }},
							row("board-issues-write", write, func() string { return locales.BoardIssuesWrite(cx) }),
						},
					}
				},
			},
		},
	}
}

// boardProjectLink leads to the GitHub project the board is in step with, and syncs with it.
func boardProjectLink(cx *core.Scope, app *state.AppState, current func() protocol.Board) core.Node {
	syncing := core.NewSignal(cx, false)
	project := func() protocol.BoardProject {
		if p := current().Project; p != nil {
			return *p
		}
		return protocol.BoardProject{}
	}
	name := func() string { return companydata.NonEmptyStr(project().Title, project().Ref()) }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
		Children: []core.Node{
			motion.Action{TestID: "board-project-link", TextFunc: name, LabelFunc: func() string { return locales.BoardGithubProjectOpen(cx, name()) }, Icon: lucide.ExternalLink, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() {
				if url := core.Untracked(cx, project).URL; url != "" {
					cx.OpenURL(url, nil)
				}
			}},
			motion.IconButton{TestID: "board-project-sync", Icon: lucide.RefreshCw, Size: 26, Disabled: syncing.Get, LabelFunc: func() string { return locales.BoardGithubProjectSync(cx) }, OnPress: func() {
				syncing.Set(true)
				app.Boards.SyncProject(core.Untracked(cx, current).ID, func() { syncing.Set(false) })
			}},
		},
	}
}

// otherProject is the choice in boardProjectPicker that takes the project of another owner.
const otherProject = "other"

// boardProjectPicker chooses the GitHub project the board is kept in step with. picked is a project as BoardProjectSetRequest takes it, empty for none, or otherProject for the one written in other.
func boardProjectPicker(cx *core.Scope, app *state.AppState, bd protocol.Board, picked, other *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	var known []protocol.BoardProject
	if bd.Project != nil {
		known = append(known, *bd.Project)
	}
	list := core.NewSignalFunc(cx, known, nil)
	failed := core.NewSignal(cx, "")
	app.Boards.ListProjects(bd.ID, func(got []protocol.BoardProject, err error) {
		if err != nil {
			failed.Set(app.UserError(err))
			return
		}
		if bd.Project != nil && !slices.ContainsFunc(got, func(p protocol.BoardProject) bool { return p.Ref() == bd.Project.Ref() }) {
			got = slices.Concat(known, got)
		}
		list.Set(got)
	})
	return core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					motion.Select[string]{
						TestID: "board-github-project",
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, p := range list.Get() {
								out = append(out, ui.Option[string]{Value: p.Ref(), Label: companydata.NonEmptyStr(p.Title, p.Ref())})
							}
							return append(out, ui.Option[string]{Value: otherProject, Label: locales.BoardGithubProjectOther(cx)})
						},
						Value:       picked.Get,
						OnChange:    picked.Set,
						OnClear:     func() { picked.Set("") },
						Placeholder: locales.BoardGithubProject(cx),
						LabelFunc:   func() string { return locales.BoardGithubProject(cx) },
						Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
					},
					core.Show{
						When: func() bool { return picked.Get() == otherProject },
						Then: func(cx *core.Scope) core.Node {
							return motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "board-github-project-ref", Value: other.Get, OnChange: other.Set, LabelFunc: func() string { return locales.BoardGithubProjectOther(cx) }, PlaceholderFunc: func() string { return locales.BoardGithubProjectRef(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(140)}}
						},
					},
				},
			},
			core.Show{
				When: func() bool { return failed.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "board-github-project-error", ContentFunc: failed.Get, Selectable: core.SelectableOn, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Danger)}
				},
			},
		},
	}
}

// boardSettingsPanel edits the board's name, the session its cards start, the hours in which it starts none, the GitHub project it is in step with, the issues it follows and what accepting a card does.
func boardSettingsPanel(cx *core.Scope, app *state.AppState, bd protocol.Board, done func()) core.Node {
	colors := ui.ColorsOf(cx)
	name := core.NewSignal(cx, bd.Name)
	session := boardSession{provider: core.NewSignal(cx, bd.Provider), model: core.NewSignal(cx, bd.Model), mode: core.NewSignal(cx, bd.ModeID), thinking: core.NewSignal(cx, bd.ThinkingOptionID)}
	deleting := core.NewSignal(cx, false)
	baseBranch := core.NewSignal(cx, bd.BaseBranch)
	archive, archiveSwitch := core.NewSignal(cx, bd.ArchiveOnAccept), &core.Ref{}
	pause := core.NewSignal(cx, bd.AutoRun.Pause)
	pauseWrong := core.NewMemo(cx, func() bool {
		_, err := protocol.NormalizePauseHours(pause.Get())
		return err != nil
	})
	projectBefore := ""
	if bd.Project != nil {
		projectBefore = bd.Project.Ref()
	}
	project, otherRef := core.NewSignal(cx, projectBefore), core.NewSignal(cx, "")
	issuesBefore := protocol.BoardIssuesSetRequest{BoardID: bd.ID}
	if bd.Issues != nil {
		issuesBefore.Follow, issuesBefore.Label, issuesBefore.Write = true, bd.Issues.Label, bd.Issues.Write
	}
	followIssues, writeIssues, issueLabel := core.NewSignal(cx, issuesBefore.Follow), core.NewSignal(cx, issuesBefore.Write), core.NewSignal(cx, issuesBefore.Label)
	saving := core.NewSignal(cx, false)
	// send makes the changes one after the other. The panel closes once the computer has them all, and stays with what was typed when it refuses one.
	send := func(changes []func(done func(ok bool))) {
		if saving.GetUntracked() {
			return
		}
		saving.Set(true)
		var next func(ok bool)
		next = func(ok bool) {
			if ok && len(changes) > 0 {
				change := changes[0]
				changes = changes[1:]
				change(next)
				return
			}
			// Dropped when the settings of another board are shown by then.
			cx.Post(func() {
				saving.Set(false)
				if ok {
					done()
				}
			})
		}
		next(true)
	}
	return core.View{
		TestID: "board-settings-panel",
		Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					motion.Input{TestID: "board-name", Value: name.Get, OnChange: name.Set, LabelFunc: func() string { return locales.BoardName(cx) }, PlaceholderFunc: func() string { return locales.BoardName(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)}},
					motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "board-base-branch", Value: baseBranch.Get, OnChange: baseBranch.Set, LabelFunc: func() string { return locales.BoardBaseBranch(cx) }, PlaceholderFunc: func() string { return locales.BoardBaseBranch(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(140)}},
				},
			},
			boardSessionPickers(cx, app, "board", session, func() protocol.Board { return app.Boards.Inherited(protocol.Board{ProjectID: bd.ProjectID}) }),
			core.Show{
				When: app.Boards.HasPause,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Textf(func() string { return locales.BoardPause(cx) }, 12.5, ui.Regular, colors.Text),
							motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "board-pause", Value: pause.Get, OnChange: pause.Set, Invalid: pauseWrong.Get, LabelFunc: func() string { return locales.BoardPause(cx) }, Placeholder: "14:00-18:00, 22-6", Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)}},
						},
					}
				},
			},
			core.Show{
				When: app.Boards.HasProjects,
				Then: func(cx *core.Scope) core.Node { return boardProjectPicker(cx, app, bd, project, otherRef) },
			},
			core.Show{
				When: app.Boards.HasIssues,
				Then: func(cx *core.Scope) core.Node { return boardIssuesPicker(cx, followIssues, writeIssues, issueLabel) },
			},
			core.View{
				LabelFor: archiveSwitch,
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					motion.Switch{Ref: archiveSwitch, TestID: "board-archive-on-accept", Checked: archive.Get, OnChange: archive.Set, LabelFunc: func() string { return locales.BoardArchiveOnAccept(cx) }, Size: ui.SizeSmall},
					theme.Textf(func() string { return locales.BoardArchiveOnAccept(cx) }, 12.5, ui.Regular, colors.Text),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					motion.Action{TestID: "board-delete", TextFunc: func() string { return locales.BoardDelete(cx) }, Icon: lucide.Trash, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { deleting.Set(true) }},
					core.View{Style: core.Style{FlexGrow: 1}},
					motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: done},
					motion.Action{
						TestID:   "board-settings-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						Disabled: pauseWrong.Get,
						Busy:     saving.Get,
						OnPress: func() {
							next := bd
							next.Name, next.BaseBranch, next.ArchiveOnAccept = name.GetUntracked(), baseBranch.GetUntracked(), archive.GetUntracked()
							next.Provider, next.Model = session.provider.GetUntracked(), session.model.GetUntracked()
							next.ModeID, next.ThinkingOptionID = session.mode.GetUntracked(), session.thinking.GetUntracked()
							changes := []func(func(bool)){func(done func(bool)) { app.Boards.SaveBoard(next, done) }}
							if hours := pause.GetUntracked(); hours != bd.AutoRun.Pause {
								changes = append(changes, func(done func(bool)) { app.Boards.SetPause(bd.ID, hours, done) })
							}
							ref := project.GetUntracked()
							if ref == otherProject {
								ref = companydata.NonEmptyStr(strings.TrimSpace(otherRef.GetUntracked()), projectBefore)
							}
							if ref != projectBefore {
								changes = append(changes, func(done func(bool)) { app.Boards.SetProject(bd.ID, ref, done) })
							}
							issues := protocol.BoardIssuesSetRequest{BoardID: bd.ID, Follow: followIssues.GetUntracked()}
							if issues.Follow {
								issues.Label, issues.Write = strings.TrimSpace(issueLabel.GetUntracked()), writeIssues.GetUntracked()
							}
							if issues != issuesBefore {
								changes = append(changes, func(done func(bool)) { app.Boards.SetIssues(issues, done) })
							}
							send(changes)
						},
					},
				},
			},
			boardDeleteDialog(cx, app, bd, deleting, done),
		},
	}
}

// boardDeleteDialog asks before bd is deleted and says what goes with it and what stays.
func boardDeleteDialog(cx *core.Scope, app *state.AppState, bd protocol.Board, open *core.Signal[bool], done func()) core.Node {
	return motion.AlertDialog{
		TestID:    "board-delete-dialog",
		Open:      open.Get,
		TitleFunc: func() string { return locales.BoardDeleteTitle(cx, bd.Name) },
		DescriptionFunc: func() string {
			text := locales.BoardDeleteCards(cx, len(app.Boards.Cards(bd.ID)))
			if bd.Project != nil || bd.Issues != nil {
				text += " " + locales.BoardDeleteGithub(cx)
			}
			return text
		},
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Actions: []ui.AlertAction{
			{TestID: "board-delete-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { open.Set(false) }},
			{
				TestID:   "board-delete-confirm",
				TextFunc: func() string { return locales.BoardDelete(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress: func() {
					open.Set(false)
					app.Boards.DeleteBoard(bd.ID)
					done()
				},
			},
		},
	}
}

// boardSession is what the cards of a board, or one card, start their sessions with while it is edited.
type boardSession struct{ provider, model, mode, thinking *core.Signal[string] }

// boardSessionPickers picks a provider and one of its models, modes and thinking levels; empty values fall back to the board's, the agent of its project, or the daemon's default provider. inherited is the board whose provider and model empty ones stand for.
func boardSessionPickers(cx *core.Scope, app *state.AppState, idPrefix string, session boardSession, inherited func() protocol.Board) core.Node {
	selected := func() protocol.ProviderSnapshotEntry {
		return app.Boards.CardProvider(session.provider.Get(), inherited().Provider)
	}
	levels := func() []protocol.AgentSelectOption {
		model := session.model.Get()
		if from := inherited(); model == "" && (session.provider.Get() == "" || session.provider.Get() == from.Provider) {
			model = from.Model
		}
		return state.ThinkingLevels(selected(), model)
	}
	// What belongs to the provider or model before goes with it.
	pickModel := func(v string) {
		session.model.Set(v)
		if !slices.ContainsFunc(core.Untracked(cx, levels), func(o protocol.AgentSelectOption) bool { return o.ID == session.thinking.GetUntracked() }) {
			session.thinking.Set("")
		}
	}
	pickProvider := func(v string) {
		before := core.Untracked(cx, selected).Provider
		session.provider.Set(v)
		now := core.Untracked(cx, selected)
		if now.Provider == before {
			return
		}
		session.thinking.Set("")
		pickModel("")
		if protocol.ResolveSessionMode(now.Modes, session.mode.GetUntracked()) == "" {
			session.mode.Set("")
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
		Children: []core.Node{
			motion.Select[string]{
				TestID: idPrefix + "-provider",
				OptionsFunc: func() []ui.Option[string] {
					var out []ui.Option[string]
					for _, p := range app.Providers.Get() {
						if p.Enabled {
							out = append(out, ui.Option[string]{Value: p.Provider, Label: companydata.NonEmptyStr(p.Label, p.Provider), Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
						}
					}
					return out
				},
				Value:       session.provider.Get,
				OnChange:    pickProvider,
				OnClear:     func() { pickProvider("") },
				Placeholder: locales.BoardProvider(cx),
				LabelFunc:   func() string { return locales.BoardProvider(cx) },
				Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
			},
			motion.Select[string]{
				TestID: idPrefix + "-model",
				OptionsFunc: func() []ui.Option[string] {
					var out []ui.Option[string]
					for _, m := range selected().Models {
						out = append(out, ui.Option[string]{Value: m.ID, Label: companydata.NonEmptyStr(m.Label, m.ID)})
					}
					return out
				},
				Value:       session.model.Get,
				OnChange:    pickModel,
				OnClear:     func() { pickModel("") },
				Disabled:    func() bool { return len(selected().Models) == 0 },
				Searchable:  true,
				Placeholder: locales.BoardModel(cx),
				LabelFunc:   func() string { return locales.BoardModel(cx) },
				Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
			},
			core.Show{When: func() bool { return len(selected().Modes) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Select[string]{
					TestID: idPrefix + "-mode",
					OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, m := range selected().Modes {
							out = append(out, ui.Option[string]{Value: m.ID, Label: companydata.NonEmptyStr(m.Label, m.ID)})
						}
						return out
					},
					// A mode set elsewhere can be written in another provider's words.
					Value: func() string {
						return companydata.NonEmptyStr(protocol.ResolveSessionMode(selected().Modes, session.mode.Get()), session.mode.Get())
					},
					OnChange:    session.mode.Set,
					OnClear:     func() { session.mode.Set("") },
					Placeholder: locales.SchedulesMode(cx),
					LabelFunc:   func() string { return locales.SchedulesMode(cx) },
					Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
				}
			}},
			core.Show{When: func() bool { return len(levels()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Select[string]{
					TestID: idPrefix + "-thinking",
					OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, o := range levels() {
							out = append(out, ui.Option[string]{Value: o.ID, Label: companydata.NonEmptyStr(o.Label, o.ID)})
						}
						return out
					},
					Value:       session.thinking.Get,
					OnChange:    session.thinking.Set,
					OnClear:     func() { session.thinking.Set("") },
					Placeholder: locales.SchedulesThinking(cx),
					LabelFunc:   func() string { return locales.SchedulesThinking(cx) },
					Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
				}
			}},
		},
	}
}

// BoardCardForm writes a new card or edits one: title, prompt, attached files and an optional provider, model, mode and thinking level. It stays open until save says that the daemon has the card.
func BoardCardForm(cx *core.Scope, app *state.AppState, card protocol.BoardCard, save func(card protocol.BoardCard, done func(ok bool)), closeForm func()) core.Node {
	if card.ID == "" {
		card.Key = state.NewCardKey()
	}
	colors := ui.ColorsOf(cx)
	title := core.NewSignal(cx, card.Title)
	prompt := core.NewSignal(cx, card.Prompt)
	session := boardSession{provider: core.NewSignal(cx, card.Provider), model: core.NewSignal(cx, card.Model), mode: core.NewSignal(cx, card.ModeID), thinking: core.NewSignal(cx, card.ThinkingOptionID)}
	attachments := core.NewSignalFunc(cx, slices.Clone(card.Attachments), nil)
	uploading := core.NewSignal(cx, 0)
	saving := core.NewSignal(cx, false)
	// The answer for a form that was closed meanwhile must not close the next one.
	closed := false
	cx.Cleanup(func() { closed = true })
	attach := func(files []state.CardFile) {
		uploading.Set(uploading.GetUntracked() + len(files))
		app.Boards.AttachFiles(files, func(att protocol.SessionAttachment, ok bool) {
			uploading.Set(uploading.GetUntracked() - 1)
			if ok {
				attachments.Set(append(slices.Clone(attachments.GetUntracked()), att))
			}
		})
	}
	paste := func(p core.PasteEvent) { attach(state.PastedCardFiles(p)) }
	dropping := core.NewSignal(cx, false)
	return core.View{
		TestID:          "board-card-form",
		OnFileDragEnter: func() { dropping.Set(true) },
		OnFileDragLeave: func() { dropping.Set(false) },
		OnFileDrop: func(uris []string) {
			dropping.Set(false)
			attach(state.CardFilesAt(uris))
		},
		Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style {
			style := core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
			if dropping.Get() {
				style.Background = colors.Raised()
			}
			return style
		},
		Children: []core.Node{
			motion.Input{TestID: "board-card-title", Value: title.Get, OnChange: title.Set, OnPaste: paste, PlaceholderFunc: func() string { return locales.BoardCardTitle(cx) }, LabelFunc: func() string { return locales.BoardCardTitle(cx) }},
			motion.Input{TestID: "board-card-prompt", Value: prompt.Get, OnChange: prompt.Set, OnPaste: paste, Multiline: true, PlaceholderFunc: func() string { return locales.BoardCardPrompt(cx) }, LabelFunc: func() string { return locales.BoardCardPrompt(cx) }},
			boardSessionPickers(cx, app, "board-card", session, func() protocol.Board { bd, _ := app.Boards.Current(); return app.Boards.Inherited(bd) }),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 4},
				Children: []core.Node{
					motion.IconButton{
						TestID:    "board-card-attach",
						Icon:      lucide.Paperclip,
						Size:      24,
						LabelFunc: func() string { return locales.BoardCardAttach(cx) },
						OnPress: func() {
							cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.BoardCardAttach(cx)}, func(files []core.File, err error) {
								if err != nil {
									app.NotifyError(err.Error())
									return
								}
								var picked []state.CardFile
								for _, f := range files {
									picked = append(picked, state.CardFileOf(f))
								}
								attach(picked)
							})
						},
					},
					core.Each(attachments.Get, func(a protocol.SessionAttachment) string { return a.Path },
						func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
							a := item()
							return motion.Action{
								Text:    a.Name,
								Icon:    lucide.X,
								Variant: ui.ButtonSecondary,
								Size:    ui.SizeSmall,
								OnPress: func() {
									attachments.Set(slices.DeleteFunc(slices.Clone(attachments.GetUntracked()), func(x protocol.SessionAttachment) bool { return x.Path == a.Path }))
								},
							}
						}),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6},
				Children: []core.Node{
					motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: closeForm},
					motion.Action{
						TestID:   "board-card-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return strings.TrimSpace(title.Get()) == "" || uploading.Get() > 0 || saving.Get() },
						OnPress: func() {
							next := card
							next.Title, next.Prompt = title.GetUntracked(), prompt.GetUntracked()
							next.Provider, next.Model, next.ModeID = session.provider.GetUntracked(), session.model.GetUntracked(), session.mode.GetUntracked()
							next.ThinkingOptionID = session.thinking.GetUntracked()
							next.Attachments = attachments.GetUntracked()
							saving.Set(true)
							save(next, func(ok bool) {
								if closed {
									return
								}
								saving.Set(false)
								if ok {
									closeForm()
								}
							})
						},
					},
				},
			},
		},
	}
}

// BoardCardView is one card: draggable to another column, with its session's live state, its error or last message, and the actions its column offers.
func BoardCardView(cx *core.Scope, app *state.AppState, item func() protocol.BoardCard, prev, next protocol.WorkspaceBoardStatus) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().ID
	editing := core.NewSignal(cx, false)
	sendingBack := core.NewSignal(cx, false)
	openingIssue := core.NewSignal(cx, false)
	card, titleSize, textSize := core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6}, core.Points(13), core.Points(11.5)
	if layout := Pages.Use(cx); layout != nil && motion.Look.Use(cx) != nil {
		card, titleSize, textSize = core.Style{Padding: core.Edges{Top: 6, Left: 16, Right: 6, Bottom: 6}, BorderWidth: 1, Gap: 4}.Merge(layout.BoardCard), 16, 13
	}
	message := core.NewSignal(cx, "")
	cardSession := func() (protocol.SessionSnapshot, bool) {
		sessionID := item().SessionID
		if sessionID == "" {
			return protocol.SessionSnapshot{}, false
		}
		if a := app.Session(sessionID); a != nil {
			return *a, true
		}
		return protocol.SessionSnapshot{}, false
	}
	needsYou := func() bool {
		if a, ok := cardSession(); ok {
			return protocol.SessionNeedsInput(a)
		}
		return item().NeedsYou
	}
	liveState := func() string {
		c := item()
		if !c.Started() || c.Status == protocol.BoardDone {
			return ""
		}
		a, ok := cardSession()
		switch {
		case !ok && app.Boards.Starting(c):
			return locales.BoardCardStarting(cx)
		case !ok:
			return ""
		case a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing:
			return locales.BoardCardRunning(cx)
		case a.UsageLimit.WaitingForReset():
			return locales.AttentionUsageLimited(cx)
		}
		return locales.BoardCardIdle(cx)
	}
	return motion.Reveal{
		When: editing.Get,
		Then: func(cx *core.Scope) core.Node {
			return BoardCardForm(cx, app, item(), app.Boards.EditCard, func() { editing.Set(false) })
		},
		Else: func(cx *core.Scope) core.Node {
			return dragdrop.Source{
				Data:    func() any { return item() },
				Preview: func(any) core.Node { return boardDragPreview(cx, item().Title) },
				View: core.View{
					TestID:    "board-card-" + id,
					LabelFunc: func() string { return item().Title },
					Style:     card,
					StyleFunc: func() core.Style {
						border := colors.Border()
						if item().Error != "" {
							border = colors.Danger()
						}
						return core.Style{Background: colors.Surface(), BorderColor: border}
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, JustifyContent: core.JustifySpaceBetween, Gap: 6},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return item().Title },
									MaxLines:    2,
									Style:       core.Style{FontSize: titleSize, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
									StyleFunc:   theme.Colored(colors.Text),
								},
								boardCardMenu(cx, app, item, editing, openingIssue),
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 4},
							Children: []core.Node{
								core.Show{
									When: func() bool { return liveState() != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.Badge{TextFunc: liveState, VariantFunc: func() ui.BadgeVariant {
											if a, ok := cardSession(); ok && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
												return ui.BadgeAccent
											}
											return ui.BadgeNeutral
										}}
									},
								},
								core.Show{
									When: needsYou,
									Then: func(cx *core.Scope) core.Node {
										return core.View{TestID: "board-card-needs-you-" + id, Children: []core.Node{
											motion.Badge{TextFunc: func() string { return locales.BoardCardNeedsYou(cx) }, Variant: ui.BadgeWarn},
										}}
									},
								},
								core.Show{
									When: func() bool {
										bd, _ := app.Boards.Current()
										return item().ByHand && item().Status == protocol.BoardTodo && bd.AutoRun.Enabled
									},
									Then: func(cx *core.Scope) core.Node {
										return core.View{TestID: "board-card-by-hand-" + id, Children: []core.Node{
											motion.Badge{TextFunc: func() string { return locales.BoardCardByHand(cx) }, Variant: ui.BadgeNeutral},
										}}
									},
								},
								core.Show{
									When: func() bool { return item().Issue != nil },
									Then: func(cx *core.Scope) core.Node {
										ref := func() string {
											if issue := item().Issue; issue != nil {
												return issue.Ref()
											}
											return ""
										}
										if issue := core.Untracked(cx, item).Issue; issue == nil || issue.URL == "" {
											return motion.Badge{TextFunc: ref, Variant: ui.BadgeNeutral}
										}
										return motion.Action{TestID: "board-card-issue-" + id, TextFunc: ref, LabelFunc: func() string { return locales.BoardCardOpenIssue(cx, ref()) }, Icon: lucide.ExternalLink, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() {
											if issue := core.Untracked(cx, item).Issue; issue != nil {
												cx.OpenURL(issue.URL, nil)
											}
										}}
									},
								},
								core.Show{
									When: func() bool { return item().Provider != "" },
									Then: func(cx *core.Scope) core.Node {
										return theme.ProviderMark{Provider: item().Provider, Size: 13}
									},
								},
							},
						},
						core.Show{
							When: func() bool { return boardCardIssueNote(cx, app, item()) != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{TestID: "board-card-closes-" + id, ContentFunc: func() string { return boardCardIssueNote(cx, app, item()) }, Style: core.Style{FontSize: textSize}, StyleFunc: theme.Colored(colors.Muted)}
							},
						},
						core.Show{
							When: func() bool { return openingIssue.Get() && item().Issue == nil },
							Then: func(cx *core.Scope) core.Node {
								sending := core.NewSignal(cx, false)
								return core.View{
									Style: core.Style{Gap: 6},
									Children: []core.Node{
										core.Text{ContentFunc: func() string { return locales.BoardCardNewIssueAsk(cx) }, Style: core.Style{FontSize: textSize}, StyleFunc: theme.Colored(colors.Text)},
										core.View{
											Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Wrap: core.Wrap, Gap: 4},
											Children: []core.Node{
												motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { openingIssue.Set(false) }},
												motion.Action{TestID: "board-card-to-issue-confirm-" + id, TextFunc: func() string { return locales.BoardCardNewIssue(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: sending.Get, OnPress: func() {
													sending.Set(true)
													app.Boards.OpenIssue(id, func() { openingIssue.Set(false) })
												}},
											},
										},
									},
								}
							},
						},
						core.Show{
							When: func() bool { return item().Error != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 4},
									Children: []core.Node{
										theme.Icon(lucide.CircleAlert, 12, colors.Danger),
										core.Text{TestID: "board-card-error-" + id, ContentFunc: func() string { return item().Error }, MaxLines: 3, Style: core.Style{FontSize: textSize, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Danger)},
									},
								}
							},
						},
						core.Show{
							When: func() bool { return item().LastMessage != "" && item().Status == protocol.BoardInReview },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "board-card-last-" + id,
									ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().LastMessage)) },
									MaxLines:    4,
									Style:       core.Style{FontSize: textSize},
									StyleFunc:   theme.Colored(colors.Muted),
								}
							},
						},
						core.Show{
							When: sendingBack.Get,
							Then: func(cx *core.Scope) core.Node {
								sending := core.NewSignal(cx, false)
								send := func() {
									msg := strings.TrimSpace(message.GetUntracked())
									if msg == "" || sending.GetUntracked() {
										return
									}
									sending.Set(true)
									app.Boards.SendBack(id, msg, func(ok bool) {
										sending.Set(false)
										if ok && strings.TrimSpace(message.GetUntracked()) == msg {
											message.Set("")
											sendingBack.Set(false)
										}
									})
								}
								return core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
									Children: []core.Node{
										motion.Input{TestID: "board-card-send-back-input-" + id, Value: message.Get, OnChange: message.Set, OnSubmit: func(string) { send() }, PlaceholderFunc: func() string { return locales.BoardCardSendBackPlaceholder(cx) }, LabelFunc: func() string { return locales.BoardCardSendBack(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}},
										motion.IconButton{TestID: "board-card-send-back-submit-" + id, Icon: lucide.CornerDownLeft, Size: 24, Disabled: sending.Get, LabelFunc: func() string { return locales.BoardCardSendBack(cx) }, OnPress: send},
									},
								}
							},
						},
						boardCardActions(cx, app, item, sendingBack, prev, next),
					},
				},
			}
		},
	}
}

// boardCardIssueNote says what happens to the issue of a card on a board that may close it.
func boardCardIssueNote(cx *core.Scope, app *state.AppState, c protocol.BoardCard) string {
	if c.Issue == nil {
		return ""
	}
	if c.Issue.Closing {
		return locales.BoardCardClosingIssue(cx, c.Issue.Ref())
	}
	if bd, _ := app.Boards.Current(); bd.ID == c.BoardID && bd.ClosesIssue(c) && c.Status != protocol.BoardDone {
		return locales.BoardCardClosesIssue(cx, c.Issue.Ref())
	}
	return ""
}

// boardCardActions are the column's actions on a card and the arrows that move it to the next column either side.
func boardCardActions(cx *core.Scope, app *state.AppState, item func() protocol.BoardCard, sendingBack *core.Signal[bool], prev, next protocol.WorkspaceBoardStatus) core.Node {
	id := item().ID
	status := func() protocol.WorkspaceBoardStatus { return item().Status }
	// One wrapping row, so a narrow column moves the buttons under the arrows instead of past the card's edge.
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 4},
		Children: []core.Node{
			core.Show{
				When: func() bool { return prev != "" },
				Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{Icon: lucide.ChevronLeft, Size: 22, LabelFunc: func() string { return locales.BoardCardMoveLeft(cx) }, OnPress: func() { app.Boards.Move(item(), prev) }}
				},
			},
			core.Show{
				When: func() bool { return next != "" },
				Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{TestID: "board-card-advance-" + id, Icon: lucide.ChevronRight, Size: 22, LabelFunc: func() string { return locales.BoardCardMoveRight(cx) }, OnPress: func() { app.Boards.Move(item(), next) }}
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{
				When: func() bool { return status() == protocol.BoardTodo && !item().Started() },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "board-card-start-" + id, TextFunc: func() string { return locales.BoardCardStart(cx) }, Icon: lucide.Play, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { app.Boards.Start(id) }}
				},
			},
			core.Show{
				When: func() bool { return app.Boards.CanStartAgain(item()) },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "board-card-start-again-" + id, TextFunc: func() string { return locales.BoardCardStartAgain(cx) }, Icon: lucide.RotateCcw, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.Boards.Start(id) }}
				},
			},
			core.Show{
				When: func() bool { return item().SessionID != "" || item().WorkspaceID != "" },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "board-card-open-" + id, TextFunc: func() string { return locales.BoardCardOpenChat(cx) }, Icon: lucide.MessageSquare, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { app.Boards.OpenChat(item()) }}
				},
			},
			core.Show{
				When: func() bool { return status() == protocol.BoardInReview && !sendingBack.Get() },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "board-card-send-back-" + id, TextFunc: func() string { return locales.BoardCardSendBack(cx) }, Icon: lucide.Undo2, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { sendingBack.Set(true) }}
				},
			},
			core.Show{
				When: func() bool { return status() == protocol.BoardInReview },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "board-card-accept-" + id, TextFunc: func() string { return locales.BoardCardAccept(cx) }, Icon: lucide.Check, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { app.Boards.Accept(id) }}
				},
			},
		},
	}
}

// boardCardMenu holds Edit, Add to the GitHub project, Open an Issue and Delete.
func boardCardMenu(cx *core.Scope, app *state.AppState, item func() protocol.BoardCard, editing, openingIssue *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	id := item().ID
	size, icon := core.Points(22), core.Points(14)
	margin := core.Edges{}
	if ui.Touch(cx) {
		// The target of a finger reaches into the card's padding.
		size, icon, margin = 44, 18, core.Edges{Top: -10, Right: -10, Bottom: -10}
	}
	return motion.Menu{
		TestID:       "board-card-menu-" + id,
		LabelFunc:    func() string { return locales.BoardCardMore(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face: motion.MenuFace{
			Style:    core.Style{Width: core.Pt(size), Height: core.Pt(size), Margin: margin, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6, FlexShrink: core.NoShrink},
			Children: []core.Node{theme.Icon(lucide.Ellipsis, icon, colors.Muted)},
		},
		Children: []core.Node{
			motion.MenuItem{TestID: "board-card-edit-" + id, TextFunc: func() string { return locales.BoardCardEdit(cx) }, Icon: lucide.Pencil, OnSelect: func() { open.Set(false); editing.Set(true) }},
			core.Show{
				When: func() bool {
					bd, _ := app.Boards.Current()
					return bd.Project != nil && item().Item == nil
				},
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "board-card-to-project-" + id, TextFunc: func() string { return locales.BoardCardAddToProject(cx) }, Icon: lucide.SquareKanban, OnSelect: func() { open.Set(false); app.Boards.AddToProject(id) }}
				},
			},
			core.Show{
				When: func() bool {
					bd, _ := app.Boards.Current()
					return bd.Issues != nil && bd.Issues.Write && item().Issue == nil
				},
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "board-card-to-issue-" + id, TextFunc: func() string { return locales.BoardCardNewIssue(cx) }, Icon: lucide.CircleDot, OnSelect: func() { open.Set(false); openingIssue.Set(true) }}
				},
			},
			motion.MenuItem{TestID: "board-card-delete-" + id, TextFunc: func() string { return locales.ActionDelete(cx) }, Icon: lucide.Trash, Variant: ui.MenuItemDanger, OnSelect: func() { open.Set(false); app.Boards.DeleteCard(id) }},
		},
	}
}

// boardDragPreview follows the pointer while a card or workspace is dragged.
func boardDragPreview(cx *core.Scope, title string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, MaxWidth: core.Pt(260)},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
		},
		Children: []core.Node{
			core.Text{Content: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}, StyleFunc: theme.Colored(colors.Text)},
		},
	}
}

// fleetBoardColumnSwitcher picks the one column a compact window shows.
func fleetBoardColumnSwitcher(cx *core.Scope, app *state.AppState, columns []FleetBoardColumn) core.Node {
	colors := ui.ColorsOf(cx)
	tabs := make([]core.Node, 0, len(columns))
	for _, col := range columns {
		c := col
		selected := func() bool { return app.Boards.Column.Get() == c.Status }
		tabs = append(tabs, motion.Button{
			TestID:    "board-column-tab-" + string(c.Status),
			LabelFunc: c.Label,
			OnPress:   func(core.PressEvent) { app.Boards.Column.Set(c.Status) },
			Style:     core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, Padding: core.Symmetric(5, 6), CornerRadius: 7},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
				}
				return core.Style{Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: c.Label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium}},
			},
		})
	}
	return core.View{
		TestID: "board-column-switcher",
		Style:  core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), CornerRadius: 9, BorderWidth: 1},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: tabs,
	}
}

// fleetWorkspaceKanbanCard is a workspace not started from one of the board's cards, in the column its sessions or its set status put it.
func fleetWorkspaceKanbanCard(cx *core.Scope, app *state.AppState, item func() fleetWorkspace, stats func() fleetWSStats, prev, next protocol.WorkspaceBoardStatus) core.Node {
	colors := ui.ColorsOf(cx)
	fw := item()
	key := fw.Key()
	title := func() string { return sidebar.TaskTitle(item().Workspace, stats().title) }
	return dragdrop.Source{
		Data:    func() any { return item() },
		Preview: func(any) core.Node { return boardDragPreview(cx, title()) },
		View: core.View{
			TestID:    "kanban-card-" + key,
			LabelFunc: title,
			Style:     core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				motion.Button{
					LabelFunc: title,
					OnPress:   func(core.PressEvent) { openFleetWorkspace(app, item()) },
					Children: []core.Node{
						core.Text{
							ContentFunc: title,
							MaxLines:    2,
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
					},
				},
				core.Show{
					When: func() bool { return item().HostName != "" },
					Then: func(cx *core.Scope) core.Node {
						return motion.Badge{TextFunc: func() string { return item().HostName }}
					},
				},
				core.Show{
					When: func() bool { return item().Workspace.Comment != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.Text{
							TestID:      "kanban-comment-" + key,
							ContentFunc: func() string { return item().Workspace.Comment },
							MaxLines:    3,
							Style:       core.Style{FontSize: 11.5},
							StyleFunc:   theme.Colored(colors.Muted),
						}
					},
				},
				core.Text{
					ContentFunc: func() string { return sidebar.BranchOrKind(cx, item().Workspace) },
					MaxLines:    1,
					Style:       core.Style{FontSize: 11},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, Gap: 4},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 4},
							Children: []core.Node{
								core.Show{
									When: func() bool { return !item().Offline && prev != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{Icon: lucide.ChevronLeft, Size: 22, LabelFunc: func() string { return locales.BoardCardMoveLeft(cx) }, OnPress: func() { app.SetHostWorkspaceBoardStatus(item().HostID, item().Workspace.ID, prev) }}
									},
								},
								core.Show{
									When: func() bool { return !item().Offline && next != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{TestID: "kanban-advance-" + key, Icon: lucide.ChevronRight, Size: 22, LabelFunc: func() string { return locales.BoardCardMoveRight(cx) }, OnPress: func() { app.SetHostWorkspaceBoardStatus(item().HostID, item().Workspace.ID, next) }}
									},
								},
							},
						},
						motion.Action{
							TextFunc: func() string { return locales.FleetOpenLane(cx) },
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress:  func() { openFleetWorkspace(app, item()) },
						},
					},
				},
			},
		},
	}
}
