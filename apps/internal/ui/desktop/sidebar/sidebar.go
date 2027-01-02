// Package sidebar is the left sidebar of the console on computers: search, bots, the list of workspaces, the destinations, and usage and hosts at its foot. What the phone's lists need too is in apps/internal/ui/sidebar.
package sidebar

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// View renders the left sidebar: a search box and +, Home with what waits on the user, the one workspace list grouped by status (or by project), and the destinations, usage and host switcher at its foot.
type View struct {
	App        *state.AppState
	OnDismiss  func()
	WithStripe bool
}

// listView is what the rows of one sidebar share: the rows in the order shown, the row the list's keys act on while the list has the keyboard focus, and whether mod is held, which shows each row's jump number.
type listView struct {
	qualifiers func() map[string]string
	pins       *core.Persisted[[]sessionPin]
	projects   *core.Persisted[[]string]
	recent     func() []shortcutSession
	threads    func() map[string][]shortcutSession
	order      func() []string
	cursor     func() string
	modHeld    func() bool
	onDismiss  func()
	idx        *sidebar.SidebarIndex
	// held are the sessions that the workspaces stood for when the sidebar was frozen, by workspace, and none while it is not.
	held func() map[string]string
	// flat draws every workspace as a row, as a heading of its conversations below it.
	flat bool
}

func (v View) Render(cx *core.Scope) core.Node {
	if !v.App.Workbench() {
		return v.list(cx)
	}
	// The overview names every place, so the rail is there only beside the list, and alone while the sidebar is folded.
	return core.Show{When: func() bool { return v.App.DesktopTasksShown() && !tasksListed(v.App) }, Then: v.overview, Else: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			workbenchDestinations(cx, v.App, v.OnDismiss),
			core.Show{When: v.App.DesktopTasksShown, Then: v.list},
		}}
	}}
}

func (v View) list(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	sh := app.Shell

	motion.Reflow(cx, &sh.Parts.SidebarList, func() {
		sh.SidebarGrouping.Get()
		sh.SidebarNested.Get()
		sh.SidebarShowBranch.Get()
		sh.SidebarShowSource.Get()
		sh.HiddenProvenance.Get()
		app.ShowArchived.Get()
		app.SidebarActiveFirst.Get()
		app.SelectedLabelID.Get()
	})
	sections := core.NewMemoFunc(cx, sh.SidebarSections, sidebar.SidebarSectionsEqual)
	// whole are the sections with what folded parent workspaces hide. Folding tidies the workspaces and is no filter, so the conversations go by these.
	whole := core.NewMemoFunc(cx, func() []state.SidebarSection {
		secs := slices.Clone(sections.Get())
		for i := range secs {
			secs[i].Workspaces = sidebar.SectionWorkspaces(app, secs[i])
		}
		return secs
	}, sidebar.SidebarSectionsEqual)
	order := core.NewMemoFunc(cx, func() []string {
		secs := sections.Get()
		total := 0
		for i := range secs {
			if !sh.SectionCollapsed(secs[i].Key) {
				total += len(secs[i].Workspaces)
			}
		}
		if total == 0 {
			return nil
		}
		ids := make([]string, 0, total)
		for i := range secs {
			if sh.SectionCollapsed(secs[i].Key) {
				continue
			}
			for j := range secs[i].Workspaces {
				ids = append(ids, secs[i].Workspaces[j].ID)
			}
		}
		return ids
	}, slices.Equal)
	listFocused := core.NewSignal(cx, false)
	filterShown := core.NewSignal(cx, app.Workbench())
	cursor := core.NewMemo(cx, func() string {
		if !listFocused.Get() {
			return ""
		}
		return sh.SidebarCursorRow()
	})
	modHeld := func() bool { return core.KeyHeld(cx, "mod") }
	idx := sidebar.NewSidebarIndex(cx, app, order.Get, cursor.Get)
	lv := listView{order: order.Get, cursor: cursor.Get, modHeld: modHeld, onDismiss: v.OnDismiss, idx: idx}
	isEmpty := func() bool {
		for _, sec := range sections.Get() {
			if len(sec.Workspaces) > 0 {
				return false
			}
		}
		if app.Workbench() && app.SidebarFilter.Get() != "" && !app.ShowArchived.Get() {
			return len(app.OtherHosts(app.SidebarFilter.Get())) == 0
		}
		return true
	}
	// Holding mod holds the list's layout as well, and closing the sidebar releases every hold it made.
	cx.Effect(func() {
		held := modHeld()
		cx.Untrack(func() { sh.FreezeSidebar(state.FreezeModifier, held) })
	})
	cx.Cleanup(func() { sh.FreezeSidebar(state.FreezePointer|state.FreezeFocus|state.FreezeModifier, false) })

	searching := func() bool { return app.Workbench() && strings.TrimSpace(app.SidebarFilter.Get()) != "" }
	sessionsOnly := core.NewSignal(cx, false)
	var pins *core.Persisted[[]sessionPin]
	pinned := func() map[string]bool { return nil }
	if app.Workbench() {
		pins = core.NewPersisted(cx, "kaji.desktop.pinned-sessions", []sessionPin{}, core.PersistOptions{})
		lv.pins = pins
		lv.projects = core.NewPersisted(cx, "kaji.desktop.thread-projects", []string{}, core.PersistOptions{})
		// held are the rows as they stood when the sidebar was frozen, or frozen anew for another host or filter.
		held := core.NewMemoFunc(cx, func() []shortcutSession {
			if app.Shell.SidebarFrozen.Get() == nil {
				return nil
			}
			return core.Untracked(cx, func() []shortcutSession { return shortcutSessions(whole.Get(), app.Sessions.Get()) })
		}, slices.Equal)
		recent := core.NewMemoFunc(cx, func() []shortcutSession {
			fresh := shortcutSessions(whole.Get(), app.Sessions.Get())
			if app.Shell.SidebarFrozen.Get() == nil {
				return fresh
			}
			return holdRows(fresh, held.Get(), func(s shortcutSession) string { return s.id }, func(now, was shortcutSession) shortcutSession {
				now.place = was.place
				return now
			})
		}, equalShortcutSessions)
		threads := core.NewMemoFunc(cx, func() map[string][]shortcutSession {
			all := recent.Get()
			if len(all) == 0 {
				return nil
			}
			counts := make(map[string]int, min(len(all), 64))
			for i := range all {
				counts[all[i].workspaceID]++
			}
			slab := make([]shortcutSession, len(all))
			out := make(map[string][]shortcutSession, len(counts))
			off := 0
			for wsID, n := range counts {
				out[wsID] = slab[off : off : off+n]
				off += n
			}
			for i := range all {
				row := all[i]
				row.qualify = false
				out[row.workspaceID] = append(out[row.workspaceID], row)
			}
			return out
		}, equalShortcutThreads)
		lv.held = core.NewMemoFunc(cx, func() map[string]string {
			if app.Shell.SidebarFrozen.Get() == nil {
				return nil
			}
			return core.Untracked(cx, func() map[string]string {
				out := make(map[string]string)
				for _, sec := range sections.Get() {
					for i := range sec.Workspaces {
						id := sec.Workspaces[i].ID
						out[id] = idx.SummaryUntracked(id).RowSessionID
					}
				}
				return out
			})
		}, maps.Equal).Get
		// listed are the conversations that a workspace's card stands for. They hold still with the cards.
		listed := core.NewMemoFunc(cx, func() map[string]bool {
			return carriedSessions(app, lv, sections.Get(), recent.Get())
		}, maps.Equal)
		pinned = pinnedSessions(cx, app, pins)
		// Who waits for the user and who is pinned stand above the projects too.
		lv.recent = core.NewMemoFunc(cx, func() []shortcutSession {
			all, hidden, pins := recent.Get(), listed.Get(), pinned()
			rows := make([]shortcutSession, 0, len(all))
			for _, s := range all {
				if !hidden[s.id] || shortcutGroupSlot(s.place, pins[s.id]) <= shortcutGroupPinned {
					rows = append(rows, s)
				}
			}
			return rows
		}, equalShortcutSessions).Get
		lv.threads = threads.Get
	}
	found := func() []sessionHit {
		return matchingSessions(app.SidebarFilter.Get(), whole.Get(), app.Sessions.Get())
	}
	// heldHits are the conversations found when the sidebar was frozen, or since then for another query.
	heldHits := core.NewMemoFunc(cx, func() []sessionHit {
		if !searching() || app.Shell.SidebarFrozen.Get() == nil {
			return nil
		}
		app.SidebarFilter.Get()
		return core.Untracked(cx, found)
	}, slices.Equal)
	hits := core.NewMemoFunc(cx, func() []sessionHit {
		if !searching() {
			return nil
		}
		if app.Shell.SidebarFrozen.Get() == nil {
			return found()
		}
		return holdRows(found(), heldHits.Get(), func(h sessionHit) string { return h.id }, func(now, _ sessionHit) sessionHit { return now })
	}, slices.Equal)
	drop := newDropTarget(cx, app)
	list := core.View{
		TestID:          "left-sidebar",
		Ref:             &sh.Parts.Sidebar.View,
		OnFileDragEnter: drop.enter,
		OnFileDragLeave: drop.leave,
		OnFileDrop:      drop.files,
		Style: core.Style{
			FlexGrow: 1,
			MinWidth: core.Pt(0),
		},
		StyleFunc: func() core.Style {
			return core.Style{
				PaddingEnv:   core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea},
				Background:   theme.SidebarSurface(cx),
				Borders:      core.Edges{Right: 1},
				BorderColors: core.EdgeColors{Right: colors.Line()},
			}
		},
		Children: []core.Node{
			drop.outline(colors),
			motion.QuietSky(colors.Accent), sidebarHeader(cx, app, filterShown, v.OnDismiss),
			projectHint(cx, app),
			topicOffer(cx, app),
			filterRow(cx, app, filterShown),
			core.Show{When: searching, Then: func(cx *core.Scope) core.Node {
				cx.Cleanup(func() { sessionsOnly.Set(false) })
				return searchScopes(cx, app, sessionsOnly, hits.Get)
			}},
			// The label the list is filtered by, clearable wherever the filter came from (the list's options, a chip on a row or the workspace header).
			shellkit.LabelFilterChip(cx, app),

			// Workspace list; its layout holds still while the pointer rests on it or the keyboard focus is in it, where its keys walk and decide its rows.
			core.Scroll{
				TestID: "sidebar-scroll",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Show{When: searching, Then: func(cx *core.Scope) core.Node {
						return sessionResults(cx, app, pins, sessionsOnly.Get, hits.Get, v.OnDismiss)
					}},
					core.Show{When: func() bool { return !sessionsOnly.Get() }, Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID:    "sidebar-list",
							Ref:       &sh.Parts.SidebarList,
							Focusable: func() bool { return true },
							LabelFunc: func() string { return locales.NavWorkspaces(cx) },
							Style:     core.Style{Padding: core.Edges{Top: 2, Right: 8, Bottom: 12, Left: 8}, Gap: 2, CornerRadius: 8},
							StyleFunc: func() core.Style {
								// The row the keys act on shows the focus. A ring around the list is for one without rows, inside it, as the scrolling clips what lies outside.
								if cursor.Get() != "" {
									return core.Style{}
								}
								return core.Style{FocusVisible: ui.FocusRing(-2)}
							},
							OnMouseEnter: func(core.MouseEvent) { sh.FreezeSidebar(state.FreezePointer, true) },
							OnMouseLeave: func(core.MouseEvent) { sh.FreezeSidebar(state.FreezePointer, false) },
							OnFocusIn: func() {
								listFocused.Set(true)
								sh.FreezeSidebar(state.FreezeFocus, true)
							},
							OnFocusOut: func() {
								listFocused.Set(false)
								sh.FreezeSidebar(state.FreezeFocus, false)
							},
							Children: []core.Node{
								core.Show{
									When: listFocused.Get,
									Then: func(cx *core.Scope) core.Node {
										return shortcuts.ListBindings(app, state.ListSidebar, func(id string) { sh.RunSidebarKey(id) })
									},
								},
								core.Show{When: func() bool { return !v.WithStripe && !app.Workbench() }, Then: func(cx *core.Scope) core.Node { return homeRow(cx, app, v.OnDismiss) }},
								botsSidebarSection(cx, app, v.OnDismiss),
								conversationHeading(cx, app, lv.recent),
								sessionShortcuts(cx, app, pins, pinned, lv.recent, searching, idx.Now.Get, v.OnDismiss),
								core.Show{
									When: isEmpty,
									Then: func(cx *core.Scope) core.Node {
										return core.Show{When: func() bool { return !app.Home.Starting() }, Then: func(cx *core.Scope) core.Node { return emptyList(cx, app) }}
									},
									Else: func(cx *core.Scope) core.Node {
										return core.EachFunc(sections.Get, func(sec state.SidebarSection) string { return sec.Key }, state.EqualSidebarSection,
											func(cx *core.Scope, item func() state.SidebarSection, _ func() int) core.Node {
												return sidebarSection(cx, app, item, lv)
											})
									},
								},
								otherHostWorkspaces(cx, app, v.OnDismiss),
							},
						}
					}},
				},
			},

			taskNavigator(cx, app),

			// Multi-select bulk actions (Paseo sidebar-selection)
			core.Show{
				When: sh.SelectionActive,
				Then: func(cx *core.Scope) core.Node { return selectionBar(cx, app, order.Get) },
			},

			sidebarFooter(cx, app, v.OnDismiss, v.WithStripe || app.Workbench()),
			sidebar.DaemonUpdateConfirm(cx, app),
		},
	}
	return list
}

// sidebarHeader is the search box, which opens the command center on the workspaces, with the list's options at its end, and + for a new task in Home's dispatch bar.
func sidebarHeader(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool], onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	if app.Workbench() {
		return workbenchHeader(cx, app, filterShown)
	}
	return core.View{
		TestID:  "sidebar-header",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			Padding:    core.Edges{Top: 12, Right: 10, Bottom: 8, Left: 10},
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(30), CornerRadius: 8, BorderWidth: 1},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					motion.Button{
						TestID:    "sidebar-search",
						LabelFunc: func() string { return locales.SidebarSearch(cx) },
						OnPress:   func(core.PressEvent) { sh.OpenWorkspaceSearch() },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pct(100), Padding: core.Edges{Left: 9, Right: 4}},
						Children: []core.Node{
							motion.Crest(lucide.Search, 24, filterShown.Get),
							core.Text{
								ContentFunc: func() string { return locales.SidebarSearch(cx) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1)},
								StyleFunc:   theme.Colored(colors.Faint),
							},
						},
					},
					ui.Tooltip{
						TextFunc: shortcuts.Tooltip(cx, app, "command-center.toggle"),
						Trigger: motion.Button{
							TestID:    "sidebar-commands",
							LabelFunc: func() string { return locales.CommandCenter(cx) },
							OnPress:   func(core.PressEvent) { app.CommandOpen.Set(true) },
							Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, MinWidth: core.Pt(24), Height: core.Pt(22), CornerRadius: 5, Padding: core.Symmetric(0, 4), FlexShrink: core.NoShrink},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
							Children: []core.Node{
								core.Show{
									When: func() bool { return sh.ShortcutCombo("command-center.toggle") != "" },
									Then: func(cx *core.Scope) core.Node {
										return core.Text{
											ContentFunc: func() string { return shortcuts.Display(cx, sh.ShortcutCombo("command-center.toggle")) },
											MaxLines:    1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted),
										}
									},
									Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Command, 13, colors.Muted) },
								},
							},
						},
					},
					ui.Tooltip{TextFunc: func() string { return locales.ShellSidebarView(cx) }, Trigger: listOptions(cx, app, filterShown)},
				},
			},
			motion.IconButton{
				TestID:    "sidebar-new",
				Icon:      lucide.Plus,
				LabelFunc: func() string { return locales.NewWorkspace(cx) },
				Tooltip:   shortcuts.Tooltip(cx, app, "workspace.new"),
				OnPress: func() {
					app.Home.Show(true)
					if onDismiss != nil {
						onDismiss()
					}
				},
			},
		},
	}
}

// Keep the disclosure beside its conversations as the project list scrolls.
func conversationHeading(cx *core.Scope, app *state.AppState, rows func() []shortcutSession) core.Node {
	if !app.Workbench() {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool {
		return !app.ShowArchived.Get() && len(rows()) > 0 && strings.TrimSpace(app.SidebarFilter.Get()) == ""
	}, Then: func(cx *core.Scope) core.Node {
		label := func() string { return locales.SettingsGroupSessions(cx) }
		expanded := func() bool { return !app.Shell.SectionCollapsed("sessions:all") }
		motion.Fold(cx, &app.Shell.Parts.SidebarList, expanded)
		return motion.Button{TestID: "sidebar-toggle-conversations", LabelFunc: label, Expanded: expanded,
			OnPress:   func(core.PressEvent) { app.Shell.ToggleSection("sessions:all") },
			Style:     core.Style{Direction: core.Row, Height: core.Pt(28), AlignItems: core.AlignCenter, Gap: 4, CornerRadius: 6, Padding: core.Symmetric(0, 6), Margin: core.Edges{Top: 6}},
			StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
			Children: []core.Node{
				theme.IconOf(func() *core.SVG {
					if expanded() {
						return lucide.ChevronDown()
					}
					return lucide.ChevronRight()
				}, 12, colors.Faint),
				core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
			}}
	}}
}

func workbenchHeader(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "sidebar-header",
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Edges{Top: 10, Right: 8, Bottom: 6, Left: 10}, FlexShrink: core.NoShrink},
		Children: []core.Node{
			motion.IconButton{TestID: "sidebar-overview-open", Icon: lucide.ArrowLeft, Size: 26, IconSize: 15, LabelFunc: func() string { return locales.OverviewBack(cx) }, OnPress: func() { listTasks(app, false) }},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Margin: core.Edges{Right: 4}}, Children: []core.Node{
				core.Show{When: func() bool { return filterShown.Get() || app.SidebarFilter.Get() != "" }, Then: func(cx *core.Scope) core.Node { return filterField(cx, app) }, Else: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return locales.NavWorkspaces(cx) }, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)}
				}},
			}},
			core.Show{When: func() bool {
				return app.ActiveNav.Get() != state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" && !app.ShowArchived.Get()
			}, Then: func(cx *core.Scope) core.Node {
				compose := func() string { return locales.SessionNew(cx) }
				return ui.Tooltip{TextFunc: compose, Trigger: motion.IconButton{
					TestID: "sidebar-compose", Icon: lucide.SquarePen, Size: 26, IconSize: 16, LabelFunc: compose,
					OnPress: func() { app.StartNewSessionDraft(); app.OpenPane(state.PaneChat) },
				}}
			}},
			ui.Tooltip{TextFunc: func() string { return locales.ShellSidebarView(cx) }, Trigger: listOptions(cx, app, filterShown)},
			motion.Button{TestID: "sidebar-new", LabelFunc: func() string { return locales.NewWorkspace(cx) }, Tooltip: core.Text{ContentFunc: shortcuts.Tooltip(cx, app, "workspace.new")}, OnPress: func(core.PressEvent) { app.Home.Show(true) },
				Style:     core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pt(30), Width: core.Pt(30), FlexShrink: core.NoShrink, CornerRadius: 8},
				StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
				Children:  []core.Node{theme.Icon(lucide.Plus, 18, colors.Text)}},
		}}
}

// NavigationWidth is reserved even when the workspace list is folded.
const NavigationWidth core.Points = 52

// Keep global destinations separate from the scrolling, filterable workspace list.
func workbenchDestinations(cx *core.Scope, app *state.AppState, dismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	closeSidebar := func() {
		if dismiss != nil {
			dismiss()
		}
	}
	compact := func() bool { return true }
	row := func(id string, icon func() *core.SVG, label func(*core.Scope) string, shortcut string, section state.NavSection) core.Node {
		open := func() bool { return app.ActiveNav.Get() == section }
		// A hidden place that is open shows where the user is, until it is left.
		return core.Show{When: func() bool { return app.Shell.ToolShown(string(section)) || open() }, Then: func(cx *core.Scope) core.Node {
			return navItem(cx, app, compact, id, icon, func() string { return label(cx) }, shortcut, open, func() { app.ActiveNav.Set(section); closeSidebar() })
		}}
	}
	home := func() string {
		if n := app.Home.WaitingCount(); n > 0 {
			return locales.NavHome(cx) + ", " + strconv.Itoa(n)
		}
		return locales.NavHome(cx)
	}
	return core.View{TestID: "workbench-navigation", Style: core.Style{Width: core.Pt(NavigationWidth), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(10, 0)},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.Mix(theme.SidebarSurface(cx), colors.Text(), 0.025)}
		},
		Children: []core.Node{
			core.Show{When: func() bool {
				return app.Bots.Enabled() && (app.Shell.ToolShown(string(state.NavBotHub)) || app.ActiveNav.Get() == state.NavBotHub)
			}, Then: func(cx *core.Scope) core.Node {
				return navItem(cx, app, compact, "nav-team", lucide.UsersRound, func() string { return locales.PhoneTeam(cx) }, "", func() bool { return app.ActiveNav.Get() == state.NavBotHub }, func() { app.Bots.SelectBot(""); closeSidebar() })
			}},
			core.View{Children: []core.Node{
				navItem(cx, app, compact, "nav-home", lucide.House, home, "", app.HomeShown, func() { app.Home.Show(false); closeSidebar() }),
				core.Show{When: func() bool { return app.Home.WaitingCount() > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "nav-home-count", ContentFunc: func() string { return strconv.Itoa(app.Home.WaitingCount()) }, Style: core.Style{Position: core.Absolute, Right: core.Pt(-4), Top: core.Pt(-4), FontWeight: ui.Semibold, FontSize: 10, Padding: core.Symmetric(1, 4), CornerRadius: 7}, StyleFunc: func() core.Style { return core.Style{Color: colors.OnAccent(), Background: colors.Accent()} }}
				}},
			}},
			row("nav-pulls", lucide.GitPullRequest, locales.PullsTitle, "", state.NavPulls),
			row("nav-task-board", lucide.SquareKanban, locales.TaskBoardTitle, "", state.NavTasks),
			row("nav-projects", lucide.FolderGit2, locales.NavProjects, "", state.NavProjects),
			row("nav-fleet", lucide.LayoutGrid, locales.NavFleet, "nav.fleet", state.NavFleet),
			row("nav-automations", lucide.Timer, locales.NavAutomations, "", state.NavAutomations),
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{When: app.OffersStudio, Then: func(cx *core.Scope) core.Node {
				return shownTool(app, string(state.NavStudio), navItem(cx, app, compact, "nav-studio", lucide.Box, func() string { return "Kaji Studio" }, "", func() bool { return false }, func() { app.OpenStudio(); closeSidebar() }))
			}},
			moreMenu(cx, app, compact, closeSidebar, true),
			navItem(cx, app, compact, "nav-settings", lucide.Settings, func() string { return locales.NavSettings(cx) }, "settings.open", func() bool { return app.ActiveNav.Get() == state.NavSettings }, func() { app.ActiveNav.Set(state.NavSettings); closeSidebar() }),
		}}
}

// homeRow shows how many workspaces on the hosts Home ranks wait on the user.
func homeRow(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	count := func() int { return app.Home.WaitingCount() }
	return motion.Button{
		TestID: "nav-home",
		LabelFunc: func() string {
			if n := count(); n > 0 {
				return locales.NavHome(cx) + ", " + strconv.Itoa(n)
			}
			return locales.NavHome(cx)
		},
		OnPress: func(core.PressEvent) {
			app.Home.Show(false)
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(7, 8), CornerRadius: 8, Margin: core.Edges{Bottom: 4}},
		StyleFunc: func() core.Style {
			if app.HomeShown() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{
			theme.KajiMark{Size: 16, TestID: "sidebar-brand-mark"},
			core.Text{
				ContentFunc: func() string { return locales.NavHome(cx) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Text),
			},
			core.Show{
				When: func() bool { return count() > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "nav-home-count",
						ContentFunc: func() string { return strconv.Itoa(count()) },
						Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium},
						StyleFunc: func() core.Style {
							return core.Style{Color: theme.AttentionColor(state.AttentionPermission, cx.Dark(), colors.Faint())}
						},
					}
				},
			},
		},
	}
}

// emptyList is the list before any workspace exists: start a task, or try the demo.
func emptyList(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nothing := func() string {
		if app.Home.Unreached() {
			return locales.PullsNotConnected(cx)
		}
		return locales.SidebarNoWorkspaces(cx)
	}
	if app.Workbench() {
		return core.View{Style: core.Style{Padding: core.Symmetric(12, 8), Gap: 6}, Children: []core.Node{
			core.Show{When: func() bool { return app.SidebarFilter.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "sidebar-no-results", ContentFunc: func() string { return locales.ContentSearchNoResults(cx) }, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Muted)}
			}, Else: func(cx *core.Scope) core.Node {
				return theme.Textf(nothing, 13, ui.Regular, colors.Muted)
			}},
		}}
	}
	return core.View{
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 10,
			BorderWidth:  1,
			Gap:          6,
			Margin:       core.Edges{Top: 8},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:  colors.Surface(),
				BorderColor: colors.Border(),
			}
		},
		Children: []core.Node{
			theme.Textf(nothing, 13, ui.Medium, colors.Text),
			core.Show{When: func() bool { return !app.Home.Unreached() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
					theme.Textf(func() string { return locales.SidebarNoWorkspacesDesc(cx) }, 12, ui.Regular, colors.Muted),
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 4}},
						Children: []core.Node{
							motion.Action{
								TestID:   "sidebar-empty-new",
								TextFunc: func() string { return locales.NewWorkspace(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Home.Show(true) },
							},
							motion.Action{
								TestID:   "sidebar-empty-demo",
								TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								// The longest label ends in an ellipsis where larger texts leave the card too narrow for it.
								Style:     core.Style{MaxWidth: core.Pct(100)},
								TextStyle: core.Style{NumberOfLines: 1, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								OnPress:   func() { app.CreateDemoWorkspace() },
							},
						},
					},
				}}
			}},
		},
	}
}

// Keep a chosen name. A branch or folder alone says little about the task a click will open.
func desktopRowTitle(w protocol.Workspace, sessionTitle string) string {
	if w.UserTitled() || w.Title != protocol.WorkspacePlaceholderTitle(w.Branch, w.Cwd) {
		return w.Title
	}
	if title := strings.TrimSpace(sessionTitle); title != "" && !protocol.IsDefaultSessionTitle(title) {
		return title
	}
	return w.Title
}

// Only abbreviate generated branch names. User titles and search results keep their exact spelling.
func shortDesktopTitle(w protocol.Workspace, title, workspace string) string {
	if w.UserTitled() || title != w.Title || title != w.Branch {
		return title
	}
	suffix, generated := strings.CutPrefix(title, "kaji/workspace-")
	if !generated || len(suffix) != 8 || strings.Trim(suffix, "0123456789abcdef") != "" {
		return title
	}
	return workspace + " " + suffix
}

// workspaceRow renders one workspace in three places: its status glyph (its jump number while mod is held), its title, and what it waits on or how long ago it was active, with its line counts. Its branch and where it came from join under the title when the list's Display options show them. nest reports the row's place in the workspace tree of a section that shows it, nil in flat sections.
func workspaceRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, lv listView, nest func() sidebar.TreeSlot) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	wsID := core.Untracked(cx, item).ID
	isSelected := func() bool { return lv.idx.IsSelected(wsID) }
	isPicked := lv.idx.PickedFor(cx, wsID)
	isCursor := func() bool { return lv.idx.IsCursor(wsID) }

	// The status glyph shows the workspace's place in the attention ranking, by shape and color: an unread finish shows a green check until read, a read workspace a small dot.
	summary := heldSummary(cx, app, lv, wsID)
	// An archived conversation is in no list, and still what its workspace was for.
	rowSession := func() *protocol.SessionSnapshot {
		if s := app.Session(summary().RowSessionID); s != nil {
			return s
		}
		last, _ := app.LastConversation(wsID)
		return last
	}
	rowSessionTitle := func() string {
		if s := rowSession(); s != nil {
			return s.Title
		}
		return ""
	}
	// Match the branch and checkout against the full title, before localizing or shortening its label.
	useTaskTitle := func() bool { return app.Workbench() && strings.TrimSpace(app.SidebarFilter.Get()) == "" }
	fullTitle := core.NewMemo(cx, func() string {
		if useTaskTitle() {
			return desktopRowTitle(item(), rowSessionTitle())
		}
		return item().Title
	}).Get
	title := core.NewMemo(cx, func() string {
		if useTaskTitle() {
			return shortDesktopTitle(item(), fullTitle(), locales.ShareWorkspace(cx))
		}
		return fullTitle()
	}).Get
	bucket := core.NewMemo(cx, func() string { return summary().Bucket }).Get
	kind := core.NewMemo(cx, func() state.AttentionKind {
		return sidebar.KindFromSummaryNow(item(), summary())
	}).Get
	// quiet is the color of a row's least important texts, which the faint one is too close to the highlight for.
	quiet := func() core.Color {
		if isSelected() {
			return colors.Muted()
		}
		return colors.Faint()
	}

	// A workspace is the card of its conversation. It stays a row in the archive, in the results of a search and above its conversations.
	carded := core.NewMemo(cx, func() bool { return !lv.flat && useTaskTitle() && !item().Archived }).Get
	alone := core.NewMemo(cx, func() bool { return !item().Archived && summary().RowSessionID == "" })
	cx.Effect(func() {
		if alone.Get() && app.Workbench() && app.ConnStatus.Get() == "connected" {
			app.ReadLastConversation(wsID)
		}
	})

	identity := func() string {
		if lv.qualifiers == nil || fullTitle() != item().Title {
			return ""
		}
		return lv.qualifiers()[wsID]
	}

	pickedTestID := "ws-picked-" + wsID
	statusTestID := "ws-status-" + wsID
	hintNum := core.NewMemo(cx, func() int {
		if !lv.modHeld() {
			return 0
		}
		return lv.idx.JumpHint(wsID)
	}).Get
	lead := core.Show{
		When: func() bool { return hintNum() > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestIDFunc:  func() string { return "ws-row-hint-" + strconv.Itoa(hintNum()) },
				ContentFunc: func() string { return strconv.Itoa(hintNum()) },
				Style:       core.Style{Width: core.Pt(14), FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter},
				StyleFunc: func() core.Style {
					return core.Style{Color: colors.Accent()}
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				TestIDFunc: func() string {
					if isPicked() {
						return pickedTestID
					}
					return statusTestID
				},
				LabelFunc: func() string {
					if isPicked() {
						return ""
					}
					return theme.AttentionLabel(cx, kind())
				},
				Style: core.Style{Width: core.Pt(14), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
				Children: []core.Node{core.Icon{
					SVGFunc: func() *core.SVG {
						if isPicked() {
							return lucide.SquareCheck()
						}
						if app.Workbench() && kind() == state.AttentionIdle {
							return lucide.Dot()
						}
						return theme.AttentionGlyph(kind())()
					},
					Style: core.Style{FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style {
						if isPicked() {
							return core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: colors.Accent()}
						}
						if app.Workbench() && kind() == state.AttentionIdle {
							return core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: colors.Faint()}
						}
						return core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: theme.AttentionColor(kind(), cx.Dark(), quiet())}
					},
				}},
			}
		},
	}

	padding := core.Symmetric(6, 8)
	status := rowStatus(cx, app, item, kind, summary, isSelected, quiet, lv.idx.Now.Get)
	counts := rowLineCounts(cx, item)
	if app.Workbench() {
		padding = core.Symmetric(5, 7)
		if nest != nil {
			padding.Left = 15
		}
		// Share the trailing column so a diff never takes space from the task name. A card has the diff in its last line.
		status = core.View{Style: core.Style{AlignItems: core.AlignEnd, Gap: 2}, Children: []core.Node{status, core.Show{When: func() bool { return !carded() }, Then: func(*core.Scope) core.Node { return rowLineCounts(cx, item) }}}}
		counts = core.Group{}
	}
	row := motion.Button{
		TestID:    "ws-row-" + item().ID,
		LabelFunc: title,
		Selected:  isPicked,
		OnPress: func(ev core.PressEvent) {
			if sh.PressWorkspaceRow(item().ID, ev.Modifiers, cx.Env().AppleKeys(), core.Untracked(cx, lv.order)) {
				return
			}
			if lv.onDismiss == nil && ev.Clicks == 2 {
				app.RenameWorkspaceID.Set(item().ID)
				return
			}
			// A card opens the conversation that it shows, and a row what the workspace had on screen last.
			if !app.OpenAttention(item().ID) && core.Untracked(cx, carded) {
				if s := core.Untracked(cx, rowSession); s != nil {
					app.OpenConversation(item().ID, s.ID)
				}
			}
			if lv.onDismiss != nil {
				lv.onDismiss()
			}
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			CornerRadius: 8,
			MinWidth:     core.Pt(0),
		},
		StyleFunc: func() core.Style {
			s := core.Style{BorderWidth: 1, BorderColor: core.Transparent}
			if isCursor() {
				s.BorderColor = colors.Accent()
			}
			if isSelected() {
				s.Background = colors.Now().Selection
			}
			return s
		},
		Children: []core.Node{rowTint(cx, lv.idx, item), core.Show{When: carded, Then: func(cx *core.Scope) core.Node {
			return workspaceCard{item: item, kind: kind, summary: summary, session: rowSession, title: title, fullTitle: fullTitle, identity: identity, quiet: quiet, lead: lead, status: status, counts: rowLineCounts(cx, item), placed: nest != nil}.render(cx, app)
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: padding, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
				lead,
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.Text{
									ContentFunc: title,
									MaxLines:    1,
									Style:       core.Style{FontSize: 13, FlexShrink: core.Shrink(1)},
									StyleFunc: func() core.Style {
										if app.Workbench() {
											if isSelected() {
												return core.Style{Color: colors.Text(), FontWeight: ui.Semibold, LineHeight: 18}
											}
											return core.Style{Color: colors.Text(), FontWeight: ui.Medium, LineHeight: 18}
										}
										if isSelected() {
											return core.Style{Color: colors.Text()}
										}
										return core.Style{Color: colors.Muted()}
									},
								},
								core.Show{When: func() bool { return identity() != "" }, Then: func(cx *core.Scope) core.Node {
									return core.Text{TestID: "ws-identity-" + item().ID, ContentFunc: identity, MaxLines: 1, Style: core.Style{FontSize: 11, MaxWidth: core.Pct(36), FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(quiet)}
								}},
								rowMutedGlyph(cx, item),
								rowRunningGlyph(cx, app, item),
							},
						},
						core.Show{
							When: func() bool { return item().Comment != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "ws-comment-" + item().ID,
									ContentFunc: func() string { return item().Comment },
									MaxLines:    1,
									Style:       core.Style{FontSize: 11.5},
									StyleFunc:   theme.Colored(colors.Muted),
								}
							},
						},
						rowDetails(cx, app, item, kind, summary, quiet, fullTitle),
					},
				},
				rowUnmergedGlyph(cx, item, quiet),
				counts,
			}}
		}}},
	}

	var trigger core.Node
	if item().Archived {
		row.Children = append(row.Children, status)
		if nest != nil {
			row.Style.FlexGrow = 1
			row.Style.FlexShrink = core.Shrink(1)
		}
		trigger = row
	} else {
		frame := rowFrame(cx, app, item, kind, row, status, carded, isSelected, isCursor, lv.idx.SnoozeOpen)
		if nest != nil {
			frame.Style.FlexGrow = 1
			frame.Style.FlexShrink = core.Shrink(1)
		}
		trigger = frame
	}
	if nest != nil {
		trigger = treeRow(cx, app, lv.idx, item, nest, trigger)
	}
	trigger = withLabelChips(cx, app, lv.idx, item, nest, carded, trigger)
	// The row's session can be dragged onto the composer to mention it, and the row onto the chat's right edge to open the workspace's most recent session in the split (its menu's Add to split does the same); on compact screens the sidebar is a sheet over the composer and there is no split, so the row only scrolls.
	menu := ui.ContextMenu{Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		return core.Group(sidebar.RowMenu(cx, app, item, bucket, summary, lv.idx))
	})}}
	if lv.onDismiss == nil {
		card := newDetailsCard(cx, app, item, kind, summary, rowSession, isSelected)
		trigger = sessionDragSource(cx, app, item, summary, card.hold, trigger)
		// Without a pointer to rest, a press on the row would open the card.
		if core.Untracked(cx, cx.Env().Desktop) {
			trigger = card.around("ws-details-"+wsID, trigger)
			menu.OnOpenChange = func(open bool, _ base.Reason) { card.hold(open) }
		}
	}
	menu.Trigger = trigger
	return menu
}

// rowRunningGlyph marks a workspace whose scripts run, such as a server left on, and names them.
func rowRunningGlyph(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	names := core.NewMemo(cx, func() string { return strings.Join(app.RunningScriptsOf(item().ID), ", ") })
	return core.Show{When: func() bool { return names.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		return ui.Tooltip{
			TestID:   "ws-running-" + item().ID,
			TextFunc: func() string { return locales.SidebarScriptsRunning(cx, names.Get()) },
			Style:    core.Style{FlexShrink: core.NoShrink},
			Trigger:  theme.Icon(lucide.Play, 11, ui.ColorsOf(cx).Muted),
		}
	}}
}

// rowUnmergedGlyph marks a workspace whose commits are not merged yet, so that finished work is not forgotten. The changes that are not committed are its line counts.
func rowUnmergedGlyph(cx *core.Scope, item func() protocol.Workspace, quiet func() core.Color) core.Node {
	text := core.NewMemo(cx, func() string { return sidebar.UnmergedText(cx, item()) })
	return core.Show{When: func() bool { return text.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		return ui.Tooltip{
			TestID:   "ws-unmerged-" + item().ID,
			TextFunc: text.Get,
			Style:    core.Style{FlexShrink: core.NoShrink},
			Trigger:  theme.Icon(lucide.GitMerge, 12, quiet),
		}
	}}
}

// rowActivityFromSummary says what the sessions of a working workspace do or wait for, or "" when that is not known.
func rowActivityFromSummary(cx *core.Scope, st sidebar.WsSessionSummary, kind state.AttentionKind) string {
	if kind != state.AttentionWorking {
		return ""
	}
	return sidebar.WorkingLabelFromSummary(cx, st)
}

// rowDetails is the line under a row's title with what its sessions do, its branch and where it came from, the last two while the list's Display options show them. The activity stands here and not beside the time, where it would take the title's room.
func rowDetails(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, summary func() sidebar.WsSessionSummary, quiet func() core.Color, title func() string) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	showOwner := func() bool { return !app.Workbench() && app.MultiHost() }
	showBranch := func() bool {
		return sh.SidebarShowBranch.Get() && (!app.Workbench() || item().CurrentBranch() == "" || item().CurrentBranch() != title())
	}
	doing := core.NewMemo(cx, func() string { return rowActivityFromSummary(cx, summary(), kind()) })
	// What a workspace waits for is long, and cut it could lose a digit of its count, so it has the line without the branch.
	waits := core.NewMemo(cx, func() bool { return doing.Get() != "" && doing.Get() == sidebar.WaitingLabelFromSummary(cx, summary()) })
	return core.Show{
		When: func() bool {
			return showBranch() || sh.SidebarShowSource.Get() || showOwner() || doing.Get() != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{When: func() bool { return doing.Get() != "" }, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "ws-activity-" + item().ID, ContentFunc: doing.Get, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)}
					}},
					core.Show{
						When: sh.SidebarShowSource.Get,
						Then: func(cx *core.Scope) core.Node { return provenanceBadge(cx, app, item, summary, quiet) },
					},
					core.Show{When: showOwner, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "ws-owner-" + item().ID, ContentFunc: app.ActiveHostName, MaxLines: 1, Style: core.Style{FontSize: 11, MaxWidth: core.Pt(88)}, StyleFunc: theme.Colored(colors.Muted)}
					}},
					core.Show{
						When: func() bool { return showBranch() && !waits.Get() },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "ws-branch-" + item().ID,
								ContentFunc: func() string { return sidebar.BranchOrKind(cx, item()) },
								MaxLines:    1,
								// The branch gives way to the activity.
								Style:     core.Style{FontSize: 11, FlexShrink: core.Shrink(1000)},
								StyleFunc: theme.Colored(quiet),
							}
						},
					},
				},
			}
		},
	}
}

// rowLineCounts is a row's added and removed lines while its checkout has changes.
func rowLineCounts(cx *core.Scope, item func() protocol.Workspace) core.Node {
	return core.Show{
		When: func() bool {
			st := item().CheckoutStatus
			return st != nil && (st.Additions > 0 || st.Deletions > 0)
		},
		Then: func(cx *core.Scope) core.Node {
			count := func(f func(*protocol.CheckoutStatus) string) func() string {
				return func() string {
					if st := item().CheckoutStatus; st != nil {
						return f(st)
					}
					return ""
				}
			}
			return core.View{
				TestID: "ws-line-counts-" + item().ID,
				Style:  core.Style{Direction: core.Row, Gap: 3, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Text{
						ContentFunc: count(func(st *protocol.CheckoutStatus) string { return "+" + strconv.Itoa(st.Additions) }),
						Style:       core.Style{FontSize: 10.5, FontFamily: ui.Mono},
						StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
					},
					core.Text{
						ContentFunc: count(func(st *protocol.CheckoutStatus) string { return "-" + strconv.Itoa(st.Deletions) }),
						Style:       core.Style{FontSize: 10.5, FontFamily: ui.Mono},
						StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
					},
				},
			}
		},
	}
}

// minuteAge writes how old something is by a clock that moves by minutes, on which seconds would stand still.
func minuteAge(d time.Duration) string { return shellkit.ShortDuration(max(d, time.Minute)) }

// rowStatus is a row's last place: what the workspace waits on while it waits on the user, its wake time while snoozed, how long its longest turn has run while it works, else how long ago it was last active.
func rowStatus(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, summary func() sidebar.WsSessionSummary, isSelected func() bool, quiet func() core.Color, now func() time.Time) core.Node {
	colors := ui.ColorsOf(cx)
	wsID := core.Untracked(cx, item).ID
	text := core.NewMemo(cx, func() string {
		return sidebar.RowTimeTextFromSummary(cx, app, item(), summary(), kind(), now(), minuteAge)
	})
	return core.Text{
		TestID:      "ws-state-" + wsID,
		ContentFunc: text.Get,
		MaxLines:    1,
		Style:       core.Style{FontSize: 11, FlexShrink: core.NoShrink, MaxWidth: core.Pt(120)},
		StyleFunc: func() core.Style {
			if k := kind(); k == state.AttentionUsageLimited || k.NeedsUser() && k != state.AttentionReady {
				// The status hues are too close to the default dark highlight for text this small; the glyph keeps its own.
				if isSelected() {
					return core.Style{FontWeight: core.FontWeightMedium, Color: colors.Text()}
				}
				return core.Style{FontWeight: core.FontWeightMedium, Color: theme.AttentionColor(kind(), cx.Dark(), quiet())}
			}
			return core.Style{Color: quiet()}
		},
	}
}

// rowHeight is about what a row of the list takes, until it was on screen.
const rowHeight core.Points = 46

// cardHeight is about what a card takes, and cardGap the space between two.
const cardHeight, cardGap core.Points = 104, 7

// Only repeated names need a second identifier. Derive these once per section so scrolling does not scan the list for each mounted row.
func checkoutQualifiers(rows []protocol.Workspace) map[string]string {
	type key struct{ title, folder string }
	names := make(map[string]int, len(rows))
	for _, w := range rows {
		names[w.Title]++
	}
	folders := make(map[key]int)
	shortIDs := make(map[string]int)
	for _, w := range rows {
		if names[w.Title] > 1 {
			folders[key{w.Title, protocol.PathName(w.Cwd)}]++
			shortIDs[w.ID[max(0, len(w.ID)-4):]]++
		}
	}
	if len(folders) == 0 {
		return nil
	}
	out := make(map[string]string)
	for _, w := range rows {
		if names[w.Title] < 2 {
			continue
		}
		folder := protocol.PathName(w.Cwd)
		if folder == "." || folder == "/" || folder == w.Title || folders[key{w.Title, folder}] > 1 {
			suffix := w.ID[max(0, len(w.ID)-4):]
			if shortIDs[suffix] > 1 {
				suffix = strings.TrimPrefix(w.ID, "ws-")
			}
			folder = "#" + suffix
		}
		out[w.ID] = folder
	}
	return out
}

// sidebarSection renders one group: a collapsible header that remembers its state across launches, then its rows.
func sidebarSection(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, lv listView) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	rows := func() []protocol.Workspace { return item().Workspaces }
	// The switch that nests rows changes a section in place, so its rows always ask for their level, which is the top one while it is off.
	nested := item().Kind == "project"
	if app.Workbench() {
		lv.qualifiers = core.NewMemoFunc(cx, func() map[string]string { return checkoutQualifiers(rows()) }, maps.Equal).Get
	}
	height, gap := rowHeight, core.Points(2)
	if app.Workbench() {
		height, gap = cardHeight, cardGap
	}
	var list core.Node = motion.Near[protocol.Workspace, string]{Items: rows, Key: func(w protocol.Workspace) string { return w.ID }, Equal: state.EqualWorkspace, Height: height, Gap: gap,
		Row: func(cx *core.Scope, w func() protocol.Workspace) core.Node {
			var nest func() sidebar.TreeSlot
			if nested {
				nest = func() sidebar.TreeSlot {
					sec, id := item(), w().ID
					return sidebar.TreeSlot{Depth: sec.Depth[id], Children: sec.Children[id], Nested: len(sec.Children) > 0}
				}
			}
			return workspaceRow(cx, app, w, lv, nest)
		}}
	terminals := func() []state.WaitingTerminal { return nil }
	if item().Kind == "inbox" && item().Name == state.InboxNeedsYou {
		filtered := func() bool { return app.SidebarFilter.Get() != "" || app.SelectedLabelID.Get() != "" }
		terminals = func() []state.WaitingTerminal {
			if filtered() {
				return nil
			}
			return app.Home.WaitingTerminals()
		}
		rowsList := list
		list = core.Group{
			core.EachFunc(terminals, func(w state.WaitingTerminal) string { return w.Terminal.ID }, state.EqualWaitingTerminal, func(cx *core.Scope, w func() state.WaitingTerminal, _ func() int) core.Node {
				return terminalRow(cx, app, w)
			}),
			core.Show{
				When: func() bool { return len(rows()) == 0 && len(terminals()) == 0 && !filtered() },
				Then: func(cx *core.Scope) core.Node { return allClear(cx) },
				Else: func(*core.Scope) core.Node { return rowsList },
			},
		}
	}
	collapsed := func() bool { return sh.SectionCollapsed(item().Key) }
	var mark core.Node = core.Group{}
	if id := item().ProjectID; item().Kind == "project" && id != "" {
		mark = shellkit.ProjectMark(cx, app, "sidebar", id, func() string { return item().Name })
	}
	top, bottom, fontSize := core.Points(8), core.Points(3), core.Points(11)
	if app.Workbench() {
		top, bottom, fontSize = 5, 5, 12.5
	}
	waits := lv.idx.SectionWaits(cx, item)
	header := motion.Button{
		TestID:    "sidebar-section-" + item().Key,
		LabelFunc: func() string { return sidebar.WithWaits(cx, sidebar.SectionTitle(cx, item()), waits()) },
		Expanded:  func() bool { return !collapsed() },
		OnPress: func(e core.PressEvent) {
			if app.Workbench() && nested && e.Modifiers.Alt {
				sh.FoldProjects(!core.Untracked(cx, collapsed))
				return
			}
			sh.ToggleSection(item().Key)
		},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Edges{Top: top, Right: 6, Bottom: bottom, Left: 6}},
		Children: []core.Node{
			theme.IconOf(func() *core.SVG {
				if collapsed() {
					return lucide.ChevronRight()
				}
				return lucide.ChevronDown()
			}, 12, colors.Faint),
			mark,
			core.Text{
				ContentFunc: func() string { return sidebar.SectionTitle(cx, item()) },
				MaxLines:    1,
				Style:       core.Style{FontSize: fontSize, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Muted),
			},
			sidebar.WaitsGlyph(cx, "sidebar-waits-"+item().Key, waits, 12),
			core.Show{When: func() bool { return !app.Workbench() || !nested || collapsed() }, Then: func(*core.Scope) core.Node {
				return core.Text{
					ContentFunc: func() string { return strconv.Itoa(len(item().Workspaces) + len(terminals())) },
					Style:       core.Style{FontSize: 11, FontFamily: ui.Mono},
					StyleFunc:   theme.Colored(colors.Faint),
				}
			}},
		},
	}
	if app.Workbench() {
		header.Style.CornerRadius = 6
		header.StyleFunc = func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} }
	}
	var headerNode core.Node = header
	if item().Kind == "project" && item().ProjectID != "" {
		headerNode = ui.ContextMenu{
			Trigger: header,
			Children: []core.Node{
				motion.MenuItem{
					TextFunc: func() string { return locales.ShellArchiveProject(cx) },
					Icon:     lucide.FolderArchive,
					OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
				},
			},
		}
	}
	if topic := item().Name; item().Kind == "topic" && topic != "" {
		headerNode = ui.ContextMenu{Trigger: header, Children: sidebar.TopicActions(cx, app, topic)}
	}
	if app.Workbench() && nested && item().ProjectID != "" {
		key := func() string { return threadsKey(app, item().ProjectID) }
		showThreads := func() bool { return slices.Contains(lv.projects.Get(), key()) }
		workspaces := list
		list = core.Show{When: func() bool {
			return showThreads() && !app.ShowArchived.Get() && strings.TrimSpace(app.SidebarFilter.Get()) == ""
		}, Then: func(cx *core.Scope) core.Node {
			return projectConversations(cx, app, item, lv)
		}, Else: func(*core.Scope) core.Node { return workspaces }}
		// Keep the action slots in layout so the title stays still on hover and keyboard focus.
		hovered, focused := core.NewSignal(cx, false), core.NewSignal(cx, false)
		headerNode = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Margin: core.Edges{Top: 6}},
			OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
			OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
			OnFocusIn:    func() { focused.Set(true) },
			OnFocusOut:   func() { focused.Set(false) },
			Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{headerNode}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
					if hovered.Get() || focused.Get() || showThreads() || cx.Env().Idiom() != core.IdiomDesktop {
						return core.Style{}
					}
					return core.Style{Opacity: core.Alpha(0)}
				}, Children: []core.Node{
					core.Show{When: func() bool { return !app.ShowArchived.Get() && strings.TrimSpace(app.SidebarFilter.Get()) == "" }, Then: func(cx *core.Scope) core.Node {
						return motion.IconButton{TestID: "project-sessions-" + item().ProjectID, Icon: lucide.MessageSquare, Size: 25, IconSize: 14, LabelFunc: func() string { return locales.NavSessions(cx) }, Selected: showThreads, OnPress: func() {
							if core.Untracked(cx, collapsed) {
								sh.ToggleSection(item().Key)
								if core.Untracked(cx, showThreads) {
									return
								}
							}
							id := core.Untracked(cx, key)
							_ = lv.projects.Update(func(list []string) []string {
								if i := slices.Index(list, id); i >= 0 {
									return slices.Delete(slices.Clone(list), i, i+1)
								}
								return append(slices.Clone(list), id)
							})
						}}
					}},
					projectCompose(cx, app, item, lv.onDismiss),
				}},
			}}
	}
	folds := &core.Ref{}
	motion.Fold(cx, folds, func() bool { return !collapsed() })
	group := core.View{
		TestID: "sidebar-group-" + item().Key,
		Ref:    folds,
		Style:  core.Style{Gap: 2},
		Children: []core.Node{
			headerNode,
			core.Show{When: func() bool { return !collapsed() }, Then: func(*core.Scope) core.Node { return list }},
		},
	}
	if item().Kind == "topic" {
		return topicDrop(cx, app, item, group)
	}
	return group
}

// The sidebar shares one index between expanded projects. Keep the workspace rows and their keyboard order even for empty checkouts.
func projectConversations(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, lv listView) core.Node {
	lv.flat = true
	return core.EachFunc(func() []protocol.Workspace { return item().Workspaces }, func(w protocol.Workspace) string { return w.ID }, state.EqualWorkspace, func(cx *core.Scope, w func() protocol.Workspace, _ func() int) core.Node {
		id := w().ID
		all := func() []shortcutSession { return lv.threads()[id] }
		expanded := core.NewSignal(cx, false)
		const preview = 5
		rows := func() []shortcutSession {
			list := all()
			if expanded.Get() {
				return list
			}
			return list[:min(len(list), preview)]
		}
		nest := func() sidebar.TreeSlot {
			sec := item()
			return sidebar.TreeSlot{Depth: sec.Depth[id], Children: sec.Children[id], Nested: len(sec.Children) > 0}
		}
		return core.Group{
			workspaceRow(cx, app, w, lv, nest),
			core.Show{When: func() bool { return len(all()) > 0 }, Then: func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				return core.View{Style: core.Style{Margin: core.Edges{Left: 16, Bottom: 4}, Padding: core.Edges{Left: 5}, Borders: core.Edges{Left: 1}}, StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}} }, Children: []core.Node{
					core.EachFunc(rows, func(r shortcutSession) string { return r.id }, equalShortcutSession, func(cx *core.Scope, r func() shortcutSession, _ func() int) core.Node {
						return conversationCard(cx, app, lv.pins, r, lv.idx.Now.Get, lv.onDismiss, "project-thread-", "project-actions-", true)
					}),
					core.Show{When: func() bool { return len(all()) > preview }, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "project-more-" + id, Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string {
							if expanded.Get() {
								return locales.StudioLess(cx)
							}
							return locales.HomeShowMore(cx, len(all())-preview)
						}, OnPress: func() { expanded.Update(func(v bool) bool { return !v }) }}
					}},
				}}
			}},
		}
	})
}

// selectionBar is shown while workspaces are selected: count, select all, archive the selection, leave select mode.
func selectionBar(cx *core.Scope, app *state.AppState, order func() []string) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return core.View{
		TestID: "sidebar-selection-bar",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        4,
			Padding:    core.Symmetric(6, 10),
			Borders:    core.Edges{Top: 1},
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.ShellSelectedCount(cx, len(sh.SelectedWorkspaceIDs.Get())) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Text),
			},
			motion.IconButton{
				TestID:    "btn-selection-all",
				Icon:      lucide.CheckCheck,
				Size:      26,
				LabelFunc: func() string { return locales.ShellSelectAll(cx) },
				OnPress:   func() { sh.SelectAllWorkspaces(core.Untracked(cx, order)) },
			},
			sidebar.SelectionMenu(cx, app, motion.MenuFace{
				Style:    core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6, FlexShrink: core.NoShrink},
				Children: []core.Node{theme.Icon(lucide.Ellipsis, 15, colors.Muted)},
			}),
			motion.IconButton{
				TestID:    "btn-selection-archive",
				Icon:      lucide.Archive,
				Size:      26,
				LabelFunc: func() string { return locales.ShellArchiveSelected(cx, len(sh.SelectedWorkspaceIDs.Get())) },
				OnPress:   func() { sh.RequestArchiveWorkspaces(sh.SelectedWorkspaceIDs.GetUntracked()) },
			},
			motion.Reveal{
				When: func() bool { return len(sh.ActiveDescendants(sh.SelectedWorkspaceIDs.Get())) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{
						TestID:    "btn-selection-archive-tree",
						Icon:      lucide.FolderTree,
						Size:      26,
						LabelFunc: func() string { return locales.ShellArchiveWithDescendants(cx) },
						OnPress:   func() { sh.RequestArchiveWithDescendants(sh.SelectedWorkspaceIDs.GetUntracked()) },
					}
				},
			},
			motion.IconButton{
				TestID:    "btn-selection-clear",
				Icon:      lucide.X,
				Size:      26,
				LabelFunc: func() string { return locales.ActionCancel(cx) },
				OnPress:   sh.ClearSelection,
			},
		},
	}
}

// splitDragPreview follows the pointer while a sidebar row is dragged towards the session split.
func splitDragPreview(cx *core.Scope, title string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 10), CornerRadius: 8, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
		Children: []core.Node{
			theme.Icon(lucide.Columns2, 13, colors.Muted),
			core.Text{Content: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, MaxWidth: core.Pt(220)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}

// A project may contain several checkouts. Ask for the destination before switching away from the current draft.
func projectCompose(cx *core.Scope, app *state.AppState, section func() state.SidebarSection, dismiss func()) core.Node {
	id := "project-compose-" + section().ProjectID
	label := func() string { return locales.SessionNew(cx) + " · " + section().Name }
	rows := func() []protocol.Workspace { return section().Workspaces }
	start := func(wsID string) {
		ws := app.Workspaces.GetUntracked()
		for i := range ws {
			w := &ws[i]
			if w.ID != wsID || w.ProjectID != section().ProjectID || w.Archived {
				continue
			}
			app.Scope.Batch(func() {
				app.SelectWorkspace(wsID)
				app.StartNewSessionDraft()
				app.OpenPane(state.PaneChat)
				app.Shell.FocusComposer.Set(true)
			})
			if dismiss != nil {
				dismiss()
			}
			return
		}
	}
	return core.Show{When: func() bool { return !app.ShowArchived.Get() && len(rows()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return len(rows()) == 1 }, Then: func(cx *core.Scope) core.Node {
			return motion.IconButton{TestID: id, LabelFunc: label, Icon: lucide.Plus, Size: 24, IconSize: 15, OnPress: func() {
				if list := core.Untracked(cx, rows); len(list) == 1 {
					start(list[0].ID)
				}
			}}
		}, Else: func(cx *core.Scope) core.Node {
			open := core.NewSignal(cx, false)
			colors := ui.ColorsOf(cx)
			return motion.Menu{TestID: id, Align: core.AlignEnd, LabelFunc: label, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, MaxHeight: 320,
				Face: motion.MenuFace{Style: core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.Plus, 15, colors.Muted)}},
				Children: []core.Node{core.Each(func() []protocol.Workspace {
					if !open.Get() {
						return nil
					}
					return rows()
				}, func(w protocol.Workspace) string { return w.ID }, func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
					wsID := item().ID
					return motion.MenuItem{TestID: "project-draft-" + wsID, Icon: lucide.GitBranch, Checked: func() bool { return app.SelectedWorkspaceID.Get() == wsID }, TextFunc: func() string {
						w := item()
						if w.Branch != "" && !w.UserTitled() {
							return w.Branch
						}
						name := w.Title
						if name == "" {
							name = w.Cwd
						}
						if w.Branch != "" && name != w.Branch {
							return name + " · " + w.Branch
						}
						return name
					}, OnSelect: func() { open.Set(false); start(wsID) }}
				})}}
		}}
	}}
}
