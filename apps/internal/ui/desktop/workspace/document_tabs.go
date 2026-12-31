package workspace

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
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The two strips line up across the divider, even when the conversation only has a draft.
func tabStripHeight(app *state.AppState) core.Points {
	if app.Workbench() {
		return 40
	}
	return 36
}

func tabStripStyle(app *state.AppState) core.Style {
	return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinWidth: core.Pt(0), Height: core.Pt(tabStripHeight(app)), FlexShrink: core.NoShrink, Padding: core.Symmetric(0, 5), Borders: core.Edges{Bottom: 1}, Gap: 3}
}

// The strip belongs to the main panel. A split and the file explorer have their own controls.
func documentTabs(cx *core.Scope, app *state.AppState, c *workspace.SessionConversation) core.Node {
	colors := ui.ColorsOf(cx)
	// Fit one complete tab before scrolling the rest. Keep the new-tab button reachable even when the strip overflows.
	tabWidth := core.NewSignal(cx, core.Points(210))
	room := core.NewSignal(cx, core.Points(0))
	compact := core.NewSignal(cx, false)
	scroll := core.Scroll{Horizontal: true, Style: core.Style{MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}}
	var gap core.Node = core.View{Style: core.Style{FlexGrow: 1}}
	if app.Workbench() {
		scroll.Style.FlexGrow = 1
		scroll.Style.FlexBasis = core.Pt(0)
		scroll.OnLayout = func(b core.Bounds) {
			room.Set(b.Size.Width)
			tabWidth.Set(min(292, max(64, b.Size.Width-3)))
		}
		gap = core.Group{}
	}
	sessions, restore := sessionTabs(cx, app, room.Get, tabWidth.Get)
	tabs := []core.Node{
		sessions,
		// An active session already owns a tab. Keep the draft reachable when no session is selected.
		core.Show{When: func() bool { return app.SelectedSession() == nil }, Then: func(cx *core.Scope) core.Node {
			return documentTab(cx, app, room.Get, state.PaneChat)
		}},
	}
	// Kaji Desktop has the tools' tabs over the tools (besideTabs).
	if !app.Workbench() {
		tabs = append(tabs, toolTabs(cx, app, room.Get, app.OpenToolPanes.Get))
	}
	scroll.Children = []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: tabs}}
	return core.View{
		TestID:    "workspace-documents",
		OnLayout:  func(b core.Bounds) { compact.Set(b.Size.Width < 300) },
		Style:     tabStripStyle(app),
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			scroll,
			newDocumentMenu(cx, app, compact.Get),
			restore,
			gap,
			canvasButton(cx, app),
			core.Show{When: func() bool { return app.ActivePane.Get() == state.PaneChat && app.SelectedSession() != nil }, Then: func(cx *core.Scope) core.Node {
				rewind := func() {
					if row, ok := lastPromptRow(c.Timeline.GetUntracked()); ok {
						app.RewindTargetRow.Set(&row)
					}
				}
				return chatHeader(cx, app, c.Conv, rewind, c.View.Get)
			}},
		},
	}
}

func toolTabs(cx *core.Scope, app *state.AppState, room func() core.Points, tools func() []state.PaneKind) core.Node {
	return core.Each(tools, func(k state.PaneKind) string { return string(k) }, func(cx *core.Scope, item func() state.PaneKind, _ func() int) core.Node {
		return documentTab(cx, app, room, item())
	})
}

// besideTabs is the strip over the tools beside Kaji Desktop's conversation. The chats that open there have a header of their own.
func besideTabs(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return app.Workbench() && state.ToolPane(app.SplitPane.Get()) }, Then: func(cx *core.Scope) core.Node {
		room := core.NewSignal(cx, core.Points(0))
		return core.View{
			TestID:    "workbench-tools",
			Style:     tabStripStyle(app),
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children: []core.Node{
				core.Scroll{Horizontal: true, OnLayout: func(b core.Bounds) { room.Set(b.Size.Width) }, Style: core.Style{MinWidth: core.Pt(0), FlexShrink: core.Shrink(1), FlexGrow: 1}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{toolTabs(cx, app, room.Get, app.BesideTools)}},
				}},
				motion.IconButton{TestID: "workbench-tools-close", Icon: lucide.X, Size: 24, LabelFunc: func() string { return locales.PaneSplitClose(cx) }, OnPress: func() { app.CloseSplit() }},
			},
		}
	}}
}

func documentLabel(cx *core.Scope, app *state.AppState, k state.PaneKind) func() string {
	if k == state.PaneGit {
		return func() string {
			if st := app.CheckoutStatus.Get(); st != nil && st.PullRequest != nil {
				return workspace.ChangeRequestRef(st.PullRequest.Forge, st.PullRequest.Number)
			}
			return workspace.ChangeRequestAbbrev(app)
		}
	}
	_, label := shellkit.PaneMeta(cx, k)
	return label
}

func documentTab(cx *core.Scope, app *state.AppState, room func() core.Points, k state.PaneKind) core.Node {
	colors := ui.ColorsOf(cx)
	label := documentLabel(cx, app, k)
	if app.Workbench() && k == state.PaneChat {
		label = func() string { return locales.SessionNew(cx) }
	}
	icon, _ := shellkit.PaneMeta(cx, k)
	active := func() bool { return app.PaneOpen(k) }
	bodyStyle := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(3, 6), Gap: 4}
	if app.Workbench() {
		bodyStyle.Height = core.Pt(30)
		bodyStyle.CornerRadius = 8
		bodyStyle.Hover = &core.Style{}
	}
	body := motion.Button{
		TestID: "tab-" + string(k), Selected: active, LabelFunc: label,
		Tooltip: theme.Textf(shortcuts.Tooltip(cx, app, "pane."+string(k)), 12, ui.Regular, colors.Text),
		OnPress: func(core.PressEvent) { app.OpenPane(k) },
		Style:   bodyStyle,
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{motion.Crest(icon, 23, active), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12.5}}},
	}
	children := []core.Node{ui.ContextMenu{Trigger: body, Children: splitItems(cx, app)}}
	var closeTab func()
	if k != state.PaneChat {
		closeTab = func() { app.Shell.CloseToolPane(k) }
		children = append(children, motion.IconButton{TestID: "tab-close-" + string(k), Icon: lucide.X, Size: 18,
			LabelFunc: func() string { return locales.PaneCloseTab(cx) + " " + label() },
			OnPress:   closeTab})
	}
	return tabFrame(cx, app, room, active, closeTab, children...)
}

// middleCloses closes a tab on a middle click, as browsers and editors do. closeTab is what the tab's close button does, nil for a tab without one.
func middleCloses(closeTab func()) func(core.AuxClickEvent) {
	if closeTab == nil {
		return nil
	}
	return func(e core.AuxClickEvent) {
		if e.Button == core.MouseButtonMiddle {
			e.StopPropagation()
			closeTab()
		}
	}
}

// shownTab is for the view of a tab in a strip that scrolls. It keeps the active tab in sight, also when the strip gets another width: room is that width.
func shownTab(cx *core.Scope, room func() core.Points, active func() bool) *core.Ref {
	ref := &core.Ref{}
	selected := core.NewMemo(cx, active)
	cx.Effect(func() {
		room()
		if selected.Get() {
			cx.Post(func() {
				if selected.GetUntracked() {
					ref.Reveal(core.RevealOptions{})
				}
			})
		}
	})
	return ref
}

// tabFrame is a tab of documentTabs' strips, kept in sight by shownTab. closeTab is middleCloses'.
func tabFrame(cx *core.Scope, app *state.AppState, room func() core.Points, active func() bool, closeTab func(), children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	selected := core.NewMemo(cx, active)
	ref := shownTab(cx, room, selected.Get)
	if app.Workbench() {
		return core.View{Ref: ref, OnAuxClick: middleCloses(closeTab), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(30), Padding: core.Edges{Right: 3}, CornerRadius: 8, FlexShrink: core.NoShrink, Transition: motion.Feedback},
			StyleFunc: func() core.Style {
				if selected.Get() {
					return core.Style{Background: ui.Alpha(colors.Text(), .065)}
				}
				return core.Style{Hover: &core.Style{Background: colors.Hover()}}
			}, Children: children}
	}
	return core.View{Ref: ref, OnAuxClick: middleCloses(closeTab), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(35), Padding: core.Edges{Right: 3, Top: 2}, Borders: core.Edges{Bottom: 2}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			if selected.Get() {
				return core.Style{Background: colors.Now().Selection, CornerRadius: 14, BorderColors: core.EdgeColors{Bottom: colors.Accent()}}
			}
			return core.Style{BorderColors: core.EdgeColors{Bottom: core.Transparent}}
		}, Children: children}
}

func tabTitle(s protocol.SessionSnapshot) string {
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	if title := protocol.DeriveSessionTitle(s.LastUserText); title != "" {
		return title
	}
	return s.ID
}

// The wide window has a tool rail. Smaller windows use the same space for documents.
func toolRailVisible(cx *core.Scope, app *state.AppState) bool {
	return app.Workbench() && !app.Shell.FocusMode.Get() && cx.Env().Window().Width >= 1100
}

// The title bar can hide the dock button independently of the terminal tool.
func toolAvailable(app *state.AppState, k state.PaneKind) bool {
	if !app.Shell.ToolShown(state.PaneTool(k)) {
		return false
	}
	switch k {
	case state.PaneDiff:
		return !app.Workbench()
	case state.PaneTerminal:
		return !app.Workbench() || !app.Shell.ToolShown(state.ToolTerminalDock) && !app.DockVisible()
	case state.PaneRepository:
		return app.RepositoryPaneAvailable()
	case state.PaneDeploy:
		return app.DeployPaneAvailable()
	}
	return true
}

func toolHasTab(app *state.AppState, k state.PaneKind) bool {
	if app.Workbench() && (!state.ToolPane(app.SplitPane.Get()) || k == state.PaneTerminal) {
		return false
	}
	return slices.Contains(app.OpenToolPanes.Get(), k)
}

func newDocumentMenu(cx *core.Scope, app *state.AppState, compact func() bool) core.Node {
	create := func() { app.StartNewSessionDraft(); app.OpenPane(state.PaneChat) }
	newChat := motion.IconButton{TestID: "workbench-new-chat", Icon: lucide.Plus, Size: 26, IconSize: 16, LabelFunc: func() string { return locales.SessionNew(cx) }, OnPress: create}
	tools := func() []state.PaneKind {
		var list []state.PaneKind
		for _, k := range []state.PaneKind{state.PaneDesign, state.PaneDiff, state.PaneGit, state.PaneEditor, state.PaneTerminal, state.PaneBrowser, state.PaneScripts, state.PaneRepository, state.PaneDeploy} {
			if !toolAvailable(app, k) || toolHasTab(app, k) {
				continue
			}
			list = append(list, k)
		}
		return list
	}
	menu := func(cx *core.Scope, combined bool) core.Node {
		open := core.NewSignal(cx, false)
		icon, label, align := lucide.Wrench, locales.SettingsTools, core.AlignEnd
		var items []core.Node
		if !app.Workbench() {
			align = core.AlignStart
		}
		if combined {
			icon, label = lucide.Plus, locales.PaneNewTab
			items = append(items, motion.MenuItem{
				TestID: "btn-new-session", TextFunc: func() string { return locales.SessionNew(cx) }, Icon: lucide.MessageSquare,
				OnSelect: func() { open.Set(false); create() },
			})
		}
		items = append(items, core.Each(tools, func(k state.PaneKind) string { return string(k) }, func(cx *core.Scope, item func() state.PaneKind, _ func() int) core.Node {
			k := item()
			icon, _ := shellkit.PaneMeta(cx, k)
			return motion.MenuItem{
				TestID: "ws-more-pane-" + string(k), TextFunc: documentLabel(cx, app, k), Icon: icon,
				Shortcut: app.Shell.ShortcutCombo("pane." + string(k)),
				OnSelect: func() { open.Set(false); app.OpenPane(k) },
			}
		}))
		return motion.Menu{TestID: "ws-new-tab", MaxHeight: 360, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			LabelFunc: func() string { return label(cx) }, Align: align, Face: headerMenuFace(cx, "ws-new-tab-icon", icon, nil, open.Get), Children: items}
	}
	if !app.Workbench() {
		return menu(cx, true)
	}
	return core.Show{When: func() bool { return !toolRailVisible(cx, app) && len(tools()) != 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: compact, Then: func(cx *core.Scope) core.Node { return menu(cx, true) }, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{newChat, menu(cx, false)}}
		}}
	}, Else: func(*core.Scope) core.Node { return newChat }}
}

func sessionTabs(cx *core.Scope, app *state.AppState, room, tabWidth func() core.Points) (core.Node, core.Node) {
	colors := ui.ColorsOf(cx)
	type strip struct{ visible, closed []protocol.SessionSnapshot }
	var (
		prevStrip strip
		hasPrev   bool
	)
	workspaceSessions := core.NewMemoFunc(cx, func() strip {
		wsID := app.SelectedWorkspaceID.Get()
		// Only fold chats reachable in the current navigator. Independent sessions and the active child's tab keep their menus and shortcuts.
		family := app.Shell.TaskFamily.Get()
		selected := app.SelectedSessionID.Get()
		var folded map[string]bool
		if n := len(family.Working) + len(family.Completed); n > 0 {
			folded = make(map[string]bool, n)
			for i := range family.Working {
				entry := &family.Working[i]
				if entry.TranscriptID == "" && entry.SessionID != selected {
					folded[entry.SessionID] = true
				}
			}
			for i := range family.Completed {
				entry := &family.Completed[i]
				if entry.TranscriptID == "" && entry.SessionID != selected {
					folded[entry.SessionID] = true
				}
			}
		}
		workbench := app.Workbench()
		var (
			visIdx, clsIdx int
			changed        = !hasPrev
			out            strip
		)
		materialize := func() {
			if !changed {
				changed = true
				if visIdx > 0 {
					out.visible = make([]protocol.SessionSnapshot, visIdx, max(visIdx+1, len(prevStrip.visible)))
					copy(out.visible, prevStrip.visible[:visIdx])
				}
				if clsIdx > 0 {
					out.closed = make([]protocol.SessionSnapshot, clsIdx, max(clsIdx+1, len(prevStrip.closed)))
					copy(out.closed, prevStrip.closed[:clsIdx])
				}
			}
		}
		app.ForEachWorkspaceSession(wsID, func(a *protocol.SessionSnapshot) {
			// Side chats open beside their parent and are listed under it, not as tabs.
			// Keep an opened archive addressable until the reader leaves it.
			if (a.Archived && !(workbench && a.ID == selected)) || a.SideChatOf != "" {
				return
			}
			if folded[a.ID] {
				return
			}
			// Painters in their lead's own workspace are many. The canvas and their lead list them.
			if lead := a.Labels[protocol.LabelCanvas]; lead != "" && lead != a.ID && a.ID != selected {
				if l := app.Session(lead); l != nil && l.WorkspaceID == wsID {
					return
				}
			}
			if app.SessionTabClosed(a.ID) {
				if !changed {
					if clsIdx < len(prevStrip.closed) && state.EqualSessionSnapshot(prevStrip.closed[clsIdx], *a) {
						clsIdx++
						return
					}
					materialize()
				}
				out.closed = append(out.closed, *a)
			} else {
				if !changed {
					if visIdx < len(prevStrip.visible) && state.EqualSessionSnapshot(prevStrip.visible[visIdx], *a) {
						visIdx++
						return
					}
					materialize()
				}
				out.visible = append(out.visible, *a)
			}
		})
		if !changed {
			if visIdx == len(prevStrip.visible) && clsIdx == len(prevStrip.closed) {
				return prevStrip
			}
			materialize()
		}
		prevStrip = out
		hasPrev = true
		return out
	}, func(a, b strip) bool {
		sameSlice := func(x, y []protocol.SessionSnapshot) bool {
			if len(x) != len(y) {
				return false
			}
			if len(x) == 0 || &x[0] == &y[0] {
				return true
			}
			return slices.EqualFunc(x, y, state.EqualSessionSnapshot)
		}
		return sameSlice(a.visible, b.visible) && sameSlice(a.closed, b.closed)
	})

	visible := func() []protocol.SessionSnapshot { return workspaceSessions.Get().visible }
	isSelectedSession := core.NewSelector(cx, app.SelectedSessionID.Get)
	idsOf := func(list []protocol.SessionSnapshot) []string {
		ids := make([]string, len(list))
		for i, s := range list {
			ids[i] = s.ID
		}
		return ids
	}
	if app.Workbench() {
		cx.Effect(func() { app.SetSessionTabs(idsOf(visible())) })
	}
	closeTabs := func(id, side string) {
		app.CloseSessionTabs(idsOf(workspaceSessions.GetUntracked().visible), id, side)
	}
	tabs := core.EachFunc(visible, func(a protocol.SessionSnapshot) string { return a.ID }, state.EqualSessionSnapshot,
		func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
			id := core.Untracked(cx, item).ID
			selected := func() bool { return isSelectedSession(id) }
			dotCol := func() core.Color {
				return theme.StateBucketDot(protocol.SessionStateBucket(item()), cx.Dark(), ui.ColorsOf(cx).Faint())
			}
			active := func() bool { return app.ActivePane.Get() == state.PaneChat && selected() }
			nameStyle := core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pt(180)}
			if app.Workbench() {
				nameStyle.FontSize = 13
				// A heavier active title would shift the tabs to its right on every selection.
				nameStyle.FontWeight = ui.Medium
				nameStyle.MaxWidth = core.Pt(250)
			}
			const closeSize = 20
			pillStyle := core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
				Padding:    core.Symmetric(4, 10),
			}
			if app.Workbench() {
				pillStyle.Height = core.Pt(30)
				pillStyle.Padding.Right = 4
				pillStyle.CornerRadius = 8
				pillStyle.Hover = &core.Style{}
			}
			pill := motion.Button{Selected: active,
				TestID:    "session-tab-" + item().ID,
				LabelFunc: func() string { return tabTitle(item()) },
				OnPress:   func(core.PressEvent) { app.SelectSession(item().ID); app.OpenPane(state.PaneChat) },
				Style:     pillStyle,
				StyleFunc: func() core.Style {
					color := colors.Muted()
					if active() {
						color = colors.Text()
					}
					width := tabWidth()
					if app.Workbench() {
						width -= closeSize
					}
					return core.Style{Color: color, MaxWidth: core.Pt(width)}
				},
				Children: []core.Node{
					core.View{
						Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
						StyleFunc: func() core.Style { return core.Style{Background: dotCol()} },
					},
					core.Text{
						ContentFunc: func() string { return tabTitle(item()) },
						MaxLines:    1,
						Style:       nameStyle,
					},
					sessionMutedGlyph(cx, item),
					core.Show{
						When: func() bool { return len(app.SessionPRRefsFor(item().ID)) > 0 },
						Then: func(cx *core.Scope) core.Node { return sessionPRBadge(cx, app, item().ID) },
					},
				},
			}
			menu := ui.ContextMenu{
				Trigger: pill,
				Children: []core.Node{
					sessionMenuItems(cx, app, func() string { return item().ID }, func(action string) string { return "session-tab-" + action + "-" + item().ID }),
					ui.MenuSeparator{},
					openInSplitItem(cx, app, "session-tab-split-"+item().ID, func() string { return item().ID }),
					sessionMuteMenu(cx, app, item),
					core.Show{
						When: func() bool { return !selected() },
						Then: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TestID:   "session-tab-reference-" + item().ID,
								Icon:     lucide.AtSign,
								TextFunc: func() string { return locales.ComposerReferenceSession(cx) },
								OnSelect: func() { app.AttachSessionRef(item().ID) },
							}
						},
					},
				},
			}
			menu.Children = append(menu.Children, ui.MenuSeparator{})
			menu.Children = append(menu.Children, splitItems(cx, app)...)
			if !app.Workbench() {
				return tabFrame(cx, app, room, active, nil, menu)
			}
			closeTab := func() { closeTabs(item().ID, "") }
			context := tabContextMenu(cx, pill, "session-tab-"+item().ID, nil, closeTab, func(side string) { closeTabs(item().ID, side) }, append([]core.Node{ui.MenuSeparator{}}, menu.Children...)...)
			dismiss := motion.IconButton{TestID: "session-tab-close-" + item().ID, Icon: lucide.X, Size: closeSize, IconSize: 12,
				Tint: func() core.Color {
					if active() {
						return colors.Muted()
					}
					return colors.Faint()
				},
				LabelFunc: func() string { return locales.ShellCloseTab(cx) + " " + tabTitle(item()) }, OnPress: closeTab}
			return tabFrame(cx, app, room, active, closeTab, context, dismiss)
		})
	if !app.Workbench() {
		return tabs, core.Group{}
	}
	return tabs, restoreSessionMenu(cx, app, func() []protocol.SessionSnapshot { return workspaceSessions.Get().closed })
}

func restoreSessionMenu(cx *core.Scope, app *state.AppState, closed func() []protocol.SessionSnapshot) core.Node {
	return core.Show{When: func() bool { return len(closed()) > 0 }, Then: func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, false)
		items := core.EachFunc(closed, func(a protocol.SessionSnapshot) string { return a.ID }, state.EqualSessionSnapshot,
			func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
				return motion.MenuItem{TestID: "session-tab-restore-" + item().ID, TextFunc: func() string { return tabTitle(item()) }, OnSelect: func() {
					open.Set(false)
					app.SelectSession(item().ID)
					app.OpenPane(state.PaneChat)
				}}
			})
		return motion.Menu{TestID: "session-tabs-restore", Align: core.AlignEnd, MaxHeight: 320, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			LabelFunc: func() string { return locales.SessionRestore(cx) }, Face: headerMenuFace(cx, "session-tabs-restore-icon", lucide.RotateCcw, nil, open.Get), Children: []core.Node{items}}
	}}
}

// The title bar owns files, review and the terminal dock. The rail keeps the other tools within reach without taking over the conversation.
func desktopToolRail(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	pinned := core.NewPersisted(cx, "kaji.desktop.rail", []state.PaneKind{state.PaneGit, state.PaneBrowser, state.PaneScripts}, core.PersistOptions{})
	open := core.NewSignal(cx, false)
	var buttons, tools []core.Node
	for _, k := range []state.PaneKind{state.PaneGit, state.PaneEditor, state.PaneBrowser, state.PaneScripts, state.PaneDesign, state.PaneRepository, state.PaneDeploy, state.PaneTerminal} {
		icon, label := shellkit.PaneMeta(cx, k)
		if k == state.PaneGit {
			icon = lucide.GitPullRequest
		}
		available := func() bool { return toolAvailable(app, k) }
		selected := func() bool { return slices.Contains(pinned.Get(), k) }
		toggle := func() {
			_ = pinned.Update(func(list []state.PaneKind) []state.PaneKind {
				if i := slices.Index(list, k); i >= 0 {
					return slices.Delete(slices.Clone(list), i, i+1)
				}
				return append(slices.Clone(list), k)
			})
		}
		tools = append(tools, core.Show{When: available, Then: func(cx *core.Scope) core.Node {
			ink := func() core.Color {
				if app.PaneOpen(k) {
					return colors.Accent()
				}
				return colors.Text()
			}
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
				core.Show{When: func() bool { return selected() || toolHasTab(app, k) }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 9, Padding: core.Symmetric(8, 9), CornerRadius: 6}, Children: []core.Node{theme.Icon(icon, 16, ink), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(ink)}}}
				}, Else: func(cx *core.Scope) core.Node {
					return motion.Button{TestID: "rail-open-" + string(k), LabelFunc: label, OnPress: func(core.PressEvent) {
						open.Set(false)
						if !core.Untracked(cx, func() bool { return app.PaneOpen(k) }) {
							app.Shell.TogglePane(k)
						}
					}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 9, Padding: core.Symmetric(8, 9), CornerRadius: 6},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children:  []core.Node{theme.Icon(icon, 16, ink), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(ink)}}}
				}},
				motion.IconButton{TestID: "rail-pin-" + string(k), Icon: lucide.Pin, Size: 28, IconSize: 14, Selected: selected,
					LabelFunc: func() string {
						if selected() {
							return locales.ActionUnpin(cx) + " " + label()
						}
						return locales.ActionPin(cx) + " " + label()
					},
					Tint: func() core.Color {
						if selected() {
							return colors.Accent()
						}
						return colors.Muted()
					}, OnPress: toggle},
			}}
		}})
		buttons = append(buttons, core.Show{When: func() bool { return available() && selected() }, Then: func(cx *core.Scope) core.Node {
			active := func() bool { return app.PaneOpen(k) }
			button := motion.IconButton{
				TestID: "rail-" + string(k), LabelFunc: label, Icon: icon, IconSize: 17, Size: 32, Selected: active,
				Tint: func() core.Color {
					if active() {
						return colors.Accent()
					}
					return colors.Muted()
				},
				OnPress: func() { app.Shell.TogglePane(k) },
			}
			return ui.ContextMenu{Trigger: button, Children: []core.Node{motion.MenuItem{TestID: "rail-unpin-" + string(k), TextFunc: func() string { return locales.ActionUnpin(cx) }, OnSelect: toggle}}}
		}})
	}
	// The anchor must stay put when a pin changes the number of buttons.
	toolbox := ui.Popover{
		TestID: "rail-tools", Placement: core.PlaceLeft, Align: core.AlignStart, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		LabelFunc: func() string { return locales.SettingsTools(cx) }, Trigger: ui.Button{Icon: lucide.Wrench, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Side: 32, IconSize: 16, Tint: colors.Muted},
		Style: core.Style{Width: core.Pt(222), Padding: core.All(7), Gap: 2},
		Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Symmetric(5, 9)}, Children: []core.Node{theme.Textf(func() string { return locales.SettingsTools(cx) }, 12, ui.Semibold, colors.Muted)}},
			core.Group(tools),
		},
	}
	return core.View{TestID: "desktop-tool-rail", Style: core.Style{Width: core.Pt(42), MinHeight: core.Pt(0), FlexShrink: core.NoShrink, Padding: core.Edges{Top: 5}, AlignItems: core.AlignCenter, Gap: 5, Borders: core.Edges{Left: 1}}, StyleFunc: func() core.Style {
		return core.Style{Background: theme.SidebarSurface(cx), BorderColors: core.EdgeColors{Left: colors.Line()}}
	}, Children: []core.Node{
		toolbox,
		core.View{Style: core.Style{Width: core.Pt(20), Height: core.Pt(1), Margin: core.Symmetric(2, 0)}, StyleFunc: theme.Filled(colors.Line)},
		core.Group(buttons),
	}}
}
