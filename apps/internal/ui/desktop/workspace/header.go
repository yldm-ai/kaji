package workspace

import (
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
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BarsHeight keeps floating panels clear of the workspace toolbar and document tabs.
func BarsHeight(app *state.AppState) core.Points {
	if app.Workbench() {
		// The window already accounts for the title bar.
		return tabStripHeight(app)
	}
	return headerHeight(app) + tabStripHeight(app)
}

func headerHeight(app *state.AppState) core.Points {
	if app.Workbench() {
		return 46
	}
	return 40
}

func DesktopHeader(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	width := core.NewSignal(cx, core.Points(0))
	shortPath := func() bool { return width.Get() < 760 }
	// Until the state of the checkout is read, and for a folder without one, nothing may stand behind the divider.
	checkout := core.NewSignal(cx, core.Points(0))
	divider := core.Show{When: func() bool { return checkout.Get() > 0 }, Then: func(*core.Scope) core.Node {
		return core.View{
			TestID:    "ws-header-divider",
			Style:     core.Style{Width: core.Pt(1), Height: core.Pt(16), Margin: core.Symmetric(0, 5), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
		}
	}}
	// Kaji Desktop has these in its title bar, over every page.
	var navigation core.Node = core.Group{}
	if !app.Workbench() {
		navigation = core.Group{
			motion.IconButton{
				TestID:    "btn-toggle-sidebar",
				Icon:      lucide.PanelLeft,
				Size:      28,
				LabelFunc: func() string { return locales.SidebarToggle(cx) },
				Tooltip:   shortcuts.Tooltip(cx, app, "sidebar.toggle.left"),
				OnPress:   func() { app.SidebarOpen.Update(func(open bool) bool { return !open }) },
			},
			shellkit.HistoryButtons(cx, app),
			core.Show{When: func() bool { return !shortPath() }, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node {
					k := app.ActivePane.Get()
					icon, label := shellkit.PaneMeta(cx, k)
					return motion.Button{TestID: "ws-active-sigil", LabelFunc: label, Tooltip: core.Text{ContentFunc: label}, OnPress: func(core.PressEvent) { app.CommandOpen.Set(true) }, Children: []core.Node{motion.Crest(icon, 32, func() bool { return true })}}
				})
			}},
		}
	}
	space := core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, Style: core.Style{FlexGrow: 1, Height: core.Pct(100)}}
	var before, after core.Node = core.Group{}, space
	if app.Workbench() {
		before, after = space, core.Group{}
	}
	return core.View{
		TestID:   "ws-header",
		Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(0, 10), Height: core.Pt(headerHeight(app)), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			if app.Workbench() {
				return core.Style{BorderColors: core.EdgeColors{Bottom: core.Transparent}}
			}
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Border()}}
		},
		Children: []core.Node{
			navigation,
			shellkit.TintBar(cx, "ws-header-tint", headerTint(app)),
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(52), FlexShrink: core.Shrink(1), MaxWidth: core.Pt(280)},
				Children: []core.Node{headerBreadcrumbs(cx, app, shortPath), headerStatusGlyph(cx, app)},
			},
			before,
			headerRun(cx, app),
			headerAutomations(cx, app),
			divider,
			core.View{
				OnLayout: func(b core.Bounds) { checkout.Set(b.Size.Width) },
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
				Children: []core.Node{repositoriesButton(cx, app), branchMenu(cx, app), shipControls(cx, app, shipToolbar)},
			},
			after,
		},
	}
}

// headerBreadcrumbs is where the workspace is: its host, its project when it has one, and its title. The host opens the hosts settings and the project the Projects screen on it.
func headerBreadcrumbs(cx *core.Scope, app *state.AppState, short func() bool) core.Node {
	// Background status refreshes must not remount an open workspace menu.
	type location struct {
		hostID, host, projectID, project, workspaceID, title string
		short                                                bool
	}
	path := core.NewMemo(cx, func() location {
		ws := app.SelectedWorkspace()
		if ws == nil {
			return location{}
		}
		loc := location{app.ActiveHostID.Get(), app.ActiveHostName(), ws.ProjectID, app.ProjectName(ws.ProjectID), ws.ID, ws.Title, short()}
		if app.Workbench() && loc.project != "" && !ws.UserTitled() && ws.Title == ws.Branch {
			loc.title = loc.project
		}
		return loc
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		loc := path.Get()
		if loc.workspaceID == "" {
			return core.Group{}
		}
		items := []string{loc.host}
		if loc.project != "" {
			items = append(items, loc.project)
		}
		items = append(items, loc.title)
		selectParent := func(i int) {
			if i == 0 {
				app.SettingsSection.Set("hosts")
				app.ActiveNav.Set(state.NavSettings)
				return
			}
			app.SelectedProjID.Set(loc.projectID)
			app.OpenProjects(state.ProjectsTabList)
		}
		title := loc.title
		if app.Workbench() && !loc.short && loc.project != "" && loc.title != loc.project {
			title = loc.project + "  /  " + loc.title
		} else if !app.Workbench() && !loc.short && loc.project != loc.title {
			title = strings.Join(items, " / ")
		}
		open := core.NewSignal(cx, false)
		closeThen := func(run func()) func() {
			return func() {
				open.Set(false)
				run()
			}
		}
		var menuItems []core.Node
		for i, title := range items[:len(items)-1] {
			menuItems = append(menuItems, motion.MenuItem{Text: title, OnSelect: closeThen(func() { selectParent(i) })})
		}
		menuItems = append(menuItems, ui.MenuSeparator{})
		return motion.Menu{
			TestID: "ws-header-more",
			Open:   open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			Label:   loc.title + ", " + locales.WorkspaceHeaderMore(cx),
			Trigger: ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
			Face: motion.MenuFace{TestID: "ws-breadcrumbs", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.Text{Content: title, MaxLines: 1, Style: core.Style{FontWeight: ui.Medium, FontSize: 13, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Text)},
				theme.Icon(lucide.ChevronDown, 11, ui.ColorsOf(cx).Muted),
			}},
			Children: append(menuItems, workspaceMenuItems(cx, app, closeThen)...),
		}
	})
}

// A named menu shows a chevron. Icon-only layout controls share the same 28 pt hit area.
func headerMenuFace(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, selected func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	size := core.Points(16)
	if text != nil {
		size = 14
	}
	children := []core.Node{theme.Icon(icon, size, colors.Muted)}
	if text != nil {
		children = append(children, core.Text{
			ContentFunc: text,
			MaxLines:    1,
			Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MaxWidth: core.Pt(180)},
			StyleFunc:   theme.Colored(colors.Text),
		}, theme.Icon(lucide.ChevronDown, 11, colors.Muted))
	}
	return motion.MenuFace{
		TestID: testID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pt(28), Gap: 4, Padding: core.Symmetric(0, 6), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(28)},
		StyleFunc: func() core.Style {
			if selected != nil && selected() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: children,
	}
}

// branchMenu is the checkout's branch, which switches to another branch or opens the PR pane to create one.
func branchMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := app.Shell.BranchMenuOpen
	cx.Cleanup(func() { open.Set(false) })
	return core.Show{
		When: func() bool {
			st := app.CheckoutStatus.Get()
			return st != nil && st.Branch != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.Menu{
				Open:         open.Get,
				OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				LabelFunc:    func() string { return locales.GitBranch(cx) },
				Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
				Face: headerMenuFace(cx, "btn-branch-switcher", lucide.GitBranch, func() string {
					if st := app.CheckoutStatus.Get(); st != nil {
						return st.Branch
					}
					return ""
				}, nil),
				Children: []core.Node{
					core.Each(app.GitBranches.Get, func(b string) string { return b },
						func(cx *core.Scope, item func() string, _ func() int) core.Node {
							br := item()
							return motion.MenuItem{
								Text:    br,
								Icon:    lucide.GitBranch,
								Checked: func() bool { st := app.CheckoutStatus.Get(); return st != nil && st.Branch == br },
								OnSelect: func() {
									open.Set(false)
									app.SwitchWorkspaceBranch(br, false, func(bool) {})
								},
							}
						}),
					ui.MenuSeparator{},
					motion.MenuItem{
						TextFunc: func() string { return locales.GitNewBranch(cx) },
						Icon:     lucide.Plus,
						OnSelect: func() {
							open.Set(false)
							app.ShowPane(state.PaneGit)
						},
					},
				},
			}
		},
	}
}

// headerStatusGlyph is the workspace's attention glyph, as its sidebar row shows it, named by its tooltip.
func headerStatusGlyph(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	kind := core.NewMemo(cx, func() state.AttentionKind {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceAttentionKind(*ws)
		}
		return state.AttentionIdle
	}).Get
	var (
		prevWSSess []protocol.SessionSnapshot
		hasPrevWS  bool
	)
	wsSessions := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		ws := app.SelectedWorkspace()
		if ws == nil {
			prevWSSess = nil
			hasPrevWS = true
			return nil
		}
		idx := 0
		changed := !hasPrevWS
		var out []protocol.SessionSnapshot
		materialize := func() {
			if !changed {
				changed = true
				if idx > 0 {
					out = make([]protocol.SessionSnapshot, idx, max(idx+1, len(prevWSSess)))
					copy(out, prevWSSess[:idx])
				}
			}
		}
		app.ForEachWorkspaceSession(ws.ID, func(a *protocol.SessionSnapshot) {
			if !changed {
				if idx < len(prevWSSess) && state.EqualSessionSnapshot(prevWSSess[idx], *a) {
					idx++
					return
				}
				materialize()
			}
			out = append(out, *a)
		})
		if !changed {
			if idx == len(prevWSSess) {
				return prevWSSess
			}
			materialize()
		}
		prevWSSess = out
		hasPrevWS = true
		return out
	}, func(a, b []protocol.SessionSnapshot) bool {
		if len(a) != len(b) {
			return false
		}
		if len(a) == 0 || &a[0] == &b[0] {
			return true
		}
		for i := range a {
			if !state.EqualSessionSnapshot(a[i], b[i]) {
				return false
			}
		}
		return true
	}).Get
	label := core.NewMemo(cx, func() string {
		k := kind()
		if ws := app.SelectedWorkspace(); ws != nil && k == state.AttentionWorking {
			sessions := wsSessions()
			hasWaitingOn := false
			for i := range sessions {
				if sessions[i].WaitingOn != nil {
					hasWaitingOn = true
					break
				}
			}
			var doing string
			if hasWaitingOn {
				_, top, _ := state.WorkspaceAttention(*ws, sessions, cx.Now())
				doing = theme.WorkingLabel(cx, sessions, ws.ID, top)
			} else {
				doing = theme.ActivityLabel(cx, state.WorkspaceActivity(sessions, ws.ID))
			}
			if doing != "" {
				return doing
			}
		}
		return theme.AttentionLabel(cx, k)
	}).Get
	return ui.Tooltip{
		TextFunc: label,
		Trigger: core.Icon{
			TestID: "ws-header-status",
			SVGFunc: func() *core.SVG {
				if kind() == state.AttentionIdle {
					return lucide.Dot()
				}
				return theme.AttentionGlyph(kind())()
			},
			LabelFunc: label,
			Style:     core.Style{Width: core.Pt(14), Height: core.Pt(14), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Color: theme.AttentionColor(kind(), cx.Dark(), colors.Faint())} },
		},
	}
}

// workspaceMenuItems are the workspace's less frequent actions, in the workspace and phone menus: its board status, external editors, labels, a new window, rename, archive, export, copy link, import session and tasks. closeThen closes the menu before an action runs.
func workspaceMenuItems(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) []core.Node {
	withWorkspace := func(run func(ws protocol.Workspace)) func() {
		return closeThen(func() {
			if ws := app.SelectedWorkspace(); ws != nil {
				run(*ws)
			}
		})
	}
	withSession := func(run func(sessionID string)) func() {
		return closeThen(func() {
			if ag := app.SelectedSession(); ag != nil {
				run(ag.ID)
			}
		})
	}
	noSession := func() bool { return app.SelectedSession() == nil }
	selected := func() protocol.Workspace {
		if ws := app.SelectedWorkspace(); ws != nil {
			return *ws
		}
		return protocol.Workspace{}
	}
	return []core.Node{
		boardStatusSubmenu(cx, app, closeThen),
		core.Show{
			When: func() bool { return app.ChoosesEditor() || len(app.Editors()) > 0 },
			Then: func(cx *core.Scope) core.Node { return externalEditorSubmenu(cx, app, closeThen) },
		},
		core.Show{
			When: func() bool {
				ws := app.SelectedWorkspace()
				return ws != nil && len(app.WorkspaceLabels(*ws)) > 0
			},
			Then: func(cx *core.Scope) core.Node { return labelsSubmenu(cx, app, closeThen) },
		},
		ui.MenuSeparator{},
		// A platform without windows, such as a phone, leaves the item out rather than showing it disabled.
		core.Show{When: func() bool { return app.Shell.OpenWindowWithWS != nil }, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   "ws-more-new-window",
				TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
				Icon:     lucide.AppWindow,
				OnSelect: withWorkspace(func(ws protocol.Workspace) {
					if fn := app.Shell.OpenWindowWithWS; fn != nil {
						fn(ws.ID)
					}
				}),
			}
		}},
		motion.MenuItem{
			TestID:   "ws-more-rename",
			TextFunc: func() string { return locales.ShellRename(cx) },
			Icon:     lucide.Pencil,
			OnSelect: withWorkspace(func(ws protocol.Workspace) { app.RenameWorkspaceID.Set(ws.ID) }),
		},
		motion.MenuItem{
			TestID:   "ws-more-archive",
			TextFunc: func() string { return locales.ShellArchiveWorkspace(cx) },
			Icon:     lucide.Archive,
			Shortcut: app.Shell.ShortcutCombo("workspace.archive"),
			Disabled: func() bool { ws := app.SelectedWorkspace(); return ws == nil || ws.Archived },
			OnSelect: withWorkspace(func(ws protocol.Workspace) { app.Shell.ConfirmArchiveWorkspace(ws, false) }),
		},
		motion.MenuItem{
			TestID:   "ws-more-export",
			TextFunc: func() string { return locales.ChatExportMarkdown(cx) },
			Icon:     lucide.Copy,
			Disabled: noSession,
			OnSelect: closeThen(app.CopyActiveConversation),
		},
		motion.MenuItem{
			TestID:   "ws-more-save",
			TextFunc: func() string { return locales.ChatSaveFile(cx) },
			Icon:     lucide.Download,
			Disabled: noSession,
			OnSelect: closeThen(app.SaveActiveConversation),
		},
		motion.MenuItem{
			TestID:   "ws-more-copy-link",
			TextFunc: func() string { return locales.ComposerCopySessionLink(cx) },
			Icon:     lucide.Link,
			Disabled: noSession,
			OnSelect: withSession(app.CopySessionLink),
		},
		shellkit.CheckoutCopyItems(cx, app, selected, func(action string) string { return "ws-more-" + action }, closeThen),
		motion.MenuItem{
			TestID:   "ws-more-import-session",
			TextFunc: func() string { return locales.ImportSessionTitle(cx) },
			Icon:     lucide.ClockFading,
			OnSelect: closeThen(func() { app.ImportSessionOpen.Set(true) }),
		},
		motion.Submenu{
			TestID: "ws-more-tasks",
			Text:   locales.WorkspaceTasks(cx),
			Icon:   lucide.ListTodo,
			Back:   locales.WorkspaceHeaderMore(cx),
			Children: []core.Node{
				motion.MenuItem{TestID: "ws-more-tasks-" + state.TaskSourceForge, TextFunc: func() string { return locales.GitIssuesTitle(cx) }, Icon: lucide.CircleDot, OnSelect: closeThen(func() { app.OpenTaskDrawer(state.TaskSourceForge) })},
				motion.MenuItem{TestID: "ws-more-tasks-" + state.TaskSourceLinear, Text: "Linear", Icon: lucide.ListTodo, OnSelect: closeThen(func() { app.OpenTaskDrawer(state.TaskSourceLinear) })},
				motion.MenuItem{TestID: "ws-more-tasks-" + state.TaskSourceJira, Text: "Jira", Icon: lucide.ListTodo, OnSelect: closeThen(func() { app.OpenTaskDrawer(state.TaskSourceJira) })},
			},
		},
	}
}

// boardStatusSubmenu moves the workspace across its board's columns.
func boardStatusSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
	status := func() protocol.WorkspaceBoardStatus {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.EffectiveBoardStatus(*ws)
		}
		return protocol.BoardTodo
	}
	item := func(s protocol.WorkspaceBoardStatus, icon func() *core.SVG) core.Node {
		return motion.MenuItem{
			TestID:   "ws-board-" + string(s),
			TextFunc: func() string { return boardStatusLabel(cx, s) },
			Icon:     icon,
			Checked:  func() bool { return status() == s },
			OnSelect: closeThen(func() {
				if ws := app.SelectedWorkspace(); ws != nil {
					app.SetWorkspaceBoardStatus(ws.ID, s)
				}
			}),
		}
	}
	// The submenu's text names the column, so it is made again as the selected workspace moves or another one opens; the menu itself stays mounted with the header.
	current := core.NewMemo(cx, status)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return motion.Submenu{
			TestID: "btn-ws-board-status",
			Text:   locales.WorkspaceBoardStatus(cx, boardStatusLabel(cx, current.Get())),
			Icon:   lucide.SquareKanban,
			Back:   locales.WorkspaceHeaderMore(cx),
			Children: []core.Node{
				item(protocol.BoardTodo, lucide.Circle),
				item(protocol.BoardInProgress, lucide.Play),
				item(protocol.BoardInReview, lucide.GitPullRequest),
				item(protocol.BoardDone, lucide.Check),
			},
		}
	})
}

// boardStatusLabel names a board column.
func boardStatusLabel(cx *core.Scope, s protocol.WorkspaceBoardStatus) string {
	switch s {
	case protocol.BoardInProgress:
		return locales.BoardInProgress(cx)
	case protocol.BoardInReview:
		return locales.BoardInReview(cx)
	case protocol.BoardDone:
		return locales.BoardDone(cx)
	}
	return locales.BoardTodo(cx)
}

// externalEditorSubmenu opens the workspace's directory in an installed editor. Workspaces of a remote host live on that machine: only editors that open SSH folders can reach them (Orca remote-ssh-editor-launch.ts).
func externalEditorSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
	editors := app.Editors()
	items := make([]core.Node, 0, len(editors)+2)
	for _, ed := range editors {
		editor := ed
		unavailable := func() bool { return !app.EditorReaches(editor) }
		item := motion.MenuItem{
			TextFunc: func() string { return locales.HeaderOpenInEditor(cx, editor.Label) },
			Icon:     lucide.ExternalLink,
			TestID:   "open-external-editor-" + editor.ID,
			Disabled: unavailable,
			OnSelect: closeThen(func() { app.OpenWorkspaceIn(editor) }),
		}
		items = append(items, core.Show{
			When: unavailable,
			Then: func(cx *core.Scope) core.Node {
				return ui.Tooltip{
					TextFunc: func() string {
						if _, isSSH, _ := app.ActiveHostLocation(); isSSH {
							return locales.EditorRemoteUnsupported(cx)
						}
						return locales.EditorRemoteNoSSH(cx)
					},
					Trigger: item,
				}
			},
			Else: func(cx *core.Scope) core.Node { return item },
		})
	}
	items = append(items, core.Show{When: app.ChoosesEditor, Then: func(cx *core.Scope) core.Node {
		choose := motion.MenuItem{
			TestID:   "open-external-editor-choose",
			TextFunc: func() string { return locales.EditorChooseApp(cx) },
			Icon:     lucide.Plus,
			OnSelect: closeThen(func() {
				pick := state.AppFiles()
				pick.Title = locales.EditorChooseAppTitle(app.Scope)
				app.Scope.PickFiles(pick, func(files []core.File, err error) {
					if err != nil {
						app.NotifyError(err.Error())
					} else if len(files) > 0 {
						app.ChooseEditor(files[0].Path)
					}
				})
			}),
		}
		if len(editors) == 0 {
			return choose
		}
		return core.Group{ui.MenuSeparator{}, choose}
	}})
	return motion.Submenu{
		TestID:   "btn-open-external-editor",
		Text:     locales.WorkspaceOpenExternal(cx),
		Icon:     lucide.ExternalLink,
		Back:     locales.WorkspaceHeaderMore(cx),
		Children: items,
	}
}

// labelsSubmenu lists the workspace's labels; choosing one filters the sidebar by it.
func labelsSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
	labels := func() []protocol.WorkspaceLabel {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceLabels(*ws)
		}
		return nil
	}
	return motion.Submenu{
		TestID: "ws-more-labels",
		Text:   locales.WorkspaceLabelsMenu(cx),
		Icon:   lucide.Tag,
		Back:   locales.WorkspaceHeaderMore(cx),
		Children: []core.Node{
			core.Each(labels, func(l protocol.WorkspaceLabel) string { return l.ID },
				func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
					l := item()
					return motion.MenuItem{
						TestID: "ws-header-label-" + l.ID,
						Text:   l.Name,
						Leading: core.View{
							Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4},
							StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityTint(l.Color, cx.Dark())} },
						},
						OnSelect: closeThen(func() { app.FilterByLabel(l.ID) }),
					}
				}),
		},
	}
}

// Pane tabs offer the two splits that Kaji can host beside a conversation.
func splitItems(cx *core.Scope, app *state.AppState) []core.Node {
	return []core.Node{
		motion.MenuItem{
			TestID:   "split-review",
			TextFunc: func() string { return locales.PaneSplitReview(cx) },
			Icon:     lucide.GitCompare,
			Shortcut: app.Shell.ShortcutCombo("split.review"),
			Checked:  func() bool { return app.SplitPane.Get() == state.PaneDiff },
			OnSelect: func() { app.ToggleReviewSplit() },
		},
		motion.MenuItem{
			TestID:   "split-session",
			TextFunc: func() string { return locales.SessionSplitToggle(cx) },
			Icon:     lucide.Columns2,
			Shortcut: app.Shell.ShortcutCombo("session.split.toggle"),
			Checked:  func() bool { return app.SplitPane.Get() == state.PaneSessionChat },
			OnSelect: app.ToggleSessionSplit,
		},
		ui.MenuSeparator{},
		motion.MenuItem{
			TestID:   "split-close",
			TextFunc: func() string { return locales.PaneSplitClose(cx) },
			Icon:     lucide.X,
			Shortcut: app.Shell.ShortcutCombo("split.close"),
			Disabled: func() bool { return app.SplitPane.Get() == "" },
			OnSelect: func() { app.CloseSplit() },
		},
	}
}
