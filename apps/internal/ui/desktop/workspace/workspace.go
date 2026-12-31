// Package workspace is the workspace of the console on computers: its header, tabs and split, the Explorer beside it, and the panes and the composer as a wide window shows them. What the phone needs too is in apps/internal/ui/workspace.
package workspace

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/design"
	"github.com/yldm-ai/kaji/apps/internal/ui/explorer"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
)

// View renders the main Workspace surface of a wide window: the header, one status bar, the optional workspace tab row, the pane with an optional side-by-side split and the toggleable Explorer (a panel, or a sheet while ExplorerSheet), and the composer dock under them. The compact layout has pages of its own (PhoneView, PhonePane).
type View struct {
	App              *state.AppState
	ExplorerSheet    func() bool
	Details, Message func() bool
}

var toolDetails = core.NewKey[func() bool]("kaji.toolDetails", func() bool { return true })

// Keep the controls mounted while the instrument is closed. The editor and terminal retain their own focus and state.
func equipment(cx *core.Scope, app *state.AppState, kind state.PaneKind, open func() bool, toggle func(), controls core.View) core.Node {
	_, title := shellkit.PaneMeta(cx, kind)
	id := "equipment-" + string(kind)
	colors := ui.ColorsOf(cx)
	controls.TestID = id + "-actions"
	controls.Style.Borders = core.Edges{}
	if app.Workbench() {
		controls.Style.Borders = core.Edges{Bottom: 1}
	} else {
		controls.Style.CornerRadius = 14
	}
	controls.StyleFunc = func() core.Style {
		if !open() {
			return core.Style{Display: core.DisplayNone}
		}
		if app.Workbench() {
			return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		}
		return core.Style{Gradients: []core.Gradient{core.LinearGradient(95, ui.Alpha(colors.Accent(), .13), ui.Alpha(colors.Inset(), .82))}}
	}
	folds := &core.Ref{}
	motion.Fold(cx, folds, open)
	return core.View{Ref: folds, Style: core.Style{FlexShrink: core.NoShrink, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Show{When: func() bool { return !toolDetails.Use(cx)() }, Then: func(cx *core.Scope) core.Node {
			return motion.Button{TestID: id, LabelFunc: title, Expanded: open, OnPress: func(core.PressEvent) { toggle() }, Style: core.Style{Direction: core.Row, AlignSelf: core.AlignCenter, AlignItems: core.AlignCenter, Gap: 9, Padding: core.Symmetric(1, 16), CornerRadius: 25, Hover: &core.Style{Background: core.RGBA(0x57e5c9, .16)}}, Children: []core.Node{
				motion.Miniature("pane-"+string(kind), 46, 42),
				theme.Textf(title, 15, ui.Semibold, colors.Accent),
				theme.IconOf(func() *core.SVG {
					if open() {
						return lucide.ChevronUp()
					}
					return lucide.ChevronDown()
				}, 16, colors.Accent),
			}}
		}},
		controls,
	}}
}

func instrumentState(cx *core.Scope) (func() bool, func()) {
	details := toolDetails.Use(cx)
	expanded := core.NewSignal(cx, false)
	return func() bool { return details() || expanded.Get() }, func() { expanded.Update(func(old bool) bool { return !old }) }
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	details := func() bool { return v.Details == nil || v.Details() }

	explorerSheet := v.ExplorerSheet
	// Restoring a workspace can republish the same tabs. Animate changes to visible tabs only.
	workspaceTabs := core.NewMemoFunc(cx, func() []string {
		if app.ShowWorkspaceTabs.Get() {
			if tabs := app.OpenWorkspaceTabs.Get(); len(tabs) > 1 {
				return tabs
			}
		}
		return nil
	}, slices.Equal)

	// The files and the split stand beside the pane, and the terminals under them all. Only a change in what shows slides them, not every pane or session switch.
	columns, panels := &core.Ref{}, &core.Ref{}
	motion.Reflow(cx, columns, func() { app.ExplorerOpen.Get(); app.SplitPane.Get() })
	motion.Fold(cx, panels, app.DockVisible)
	// rowWidth is the pane row's width, which the split's remembered ratio applies to.
	rowWidth := core.NewSignal(cx, core.Points(0))
	rowHeight := core.NewSignal(cx, core.Points(0))
	// conv is the chat's transcript, which the composer under every pane stands over while the chat shows.
	conv := chat.NewConversationState(cx)
	conversation := workspace.NewSessionConversation(cx, app, app.SelectedSessionID.Get, conv)
	conversation.Reading.Follow(cx, "main", func() bool {
		return app.ActiveNav.Get() == state.NavWorkspace && (app.ActivePane.Get() == state.PaneChat || app.SplitPane.Get() == state.PaneChat)
	})
	conversation.FollowPromptKeys(cx, state.ChatPaneMain)
	workspace.TranslateArrivals(cx, conversation, nil)

	repository := newRepositoryPane(cx, app)

	renderPane := func(kind state.PaneKind) core.Node {
		switch kind {
		case state.PaneSideChat:
			return sideChatPane(cx, app)
		case state.PaneSessionChat:
			return sessionSplitPane(cx, app)
		case state.PaneTerminal, state.PaneEditor, state.PaneDiff, state.PaneGit, state.PaneBrowser, state.PaneScripts, state.PaneDesign, state.PaneDeploy, state.PaneCanvas:
			return toolPane(cx, app, kind)
		case state.PaneRepository:
			return repository.node(cx)
		default:
			return chatPane(cx, app, conversation)
		}
	}
	toolDetails.Provide(cx, details)

	return core.Show{
		When: func() bool { return app.SelectedWorkspace() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-surface",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					// Desktop navigation adapts to the space beside the sidebar.
					core.Show{When: func() bool { return !app.Workbench() && details() }, Then: func(cx *core.Scope) core.Node { return DesktopHeader(cx, app) }},

					// One status bar for the workspace's notices, the most pressing first.
					statusBar(cx, app),

					repository.keeper(),

					// Multi-Workspace Tab Strip (desktop, when the setting shows it and 2+ workspaces are open)
					motion.Reveal{
						When: func() bool { return details() && len(workspaceTabs.Get()) > 1 },
						Then: func(cx *core.Scope) core.Node {
							tabs := &core.Ref{}
							tabRoom := core.NewSignal(cx, core.Points(0))
							motion.Reflow(cx, tabs, func() { workspaceTabs.Get() })
							wsTitles := core.NewMemoFunc(cx, func() map[string]string {
								ws := app.Workspaces.Get()
								m := make(map[string]string, len(ws))
								for i := range ws {
									m[ws[i].ID] = ws[i].Title
								}
								return m
							}, maps.Equal)
							isActiveTab := core.NewSelector(cx, app.SelectedWorkspaceID.Get)
							return core.Scroll{
								Horizontal: true,
								OnLayout:   func(b core.Bounds) { tabRoom.Set(b.Size.Width) },
								Style: core.Style{
									Borders:    core.Edges{Bottom: 1},
									FlexShrink: core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Ref:   tabs,
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 10)},
										Children: []core.Node{
											core.Each(workspaceTabs.Get, func(id string) string { return id },
												func(cx *core.Scope, item func() string, _ func() int) core.Node {
													wsID := item()
													active := func() bool { return isActiveTab(wsID) }
													title := func() string {
														if t, ok := wsTitles.Get()[wsID]; ok {
															return t
														}
														return wsID
													}
													closeTab := func() { app.CloseWorkspaceTab(wsID) }
													rename := func() { app.RenameWorkspaceID.Set(wsID) }
													chip := core.View{
														TestID:     "ws-tab-" + wsID,
														Ref:        shownTab(cx, tabRoom.Get, active),
														OnAuxClick: middleCloses(closeTab),
														Style: core.Style{
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          4,
															Padding:      core.Symmetric(2, 8),
															CornerRadius: 6,
															BorderWidth:  1,
														},
														StyleFunc: func() core.Style {
															if active() {
																return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
															}
															return core.Style{BorderColor: colors.Line()}
														},
														Children: []core.Node{
															motion.Button{
																LabelFunc: title,
																OnPress: func(e core.PressEvent) {
																	app.SelectWorkspace(wsID)
																	if e.Clicks == 2 {
																		rename()
																	}
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: title,
																		MaxLines:    1,
																		Style:       core.Style{FontSize: 11.5, MaxWidth: core.Pt(160)},
																		StyleFunc: func() core.Style {
																			if active() {
																				return core.Style{Color: colors.Text()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																},
															},
															motion.IconButton{
																Icon:      lucide.X,
																Size:      14,
																LabelFunc: func() string { return locales.ShellCloseTab(cx) },
																OnPress:   closeTab,
															},
														},
													}
													return tabContextMenu(cx, chip, "ws-tab-menu-"+wsID,
														nil, closeTab,
														func(side string) { app.Shell.CloseWorkspaceTabs(app.Shell.WorkspaceTabsBeside(wsID, side)) },
														motion.MenuItem{
															TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
															Icon:     lucide.AppWindow,
															Disabled: func() bool { return app.Shell.OpenWindowWithWS == nil },
															OnSelect: func() {
																if fn := app.Shell.OpenWindowWithWS; fn != nil {
																	fn(wsID)
																}
															},
														},
														motion.MenuItem{
															TextFunc: func() string { return locales.ShellRename(cx) },
															Icon:     lucide.Pencil,
															OnSelect: rename,
														})
												}),
										},
									},
								},
							}
						},
					},

					// The workspace row stays mounted while the bottom tool window opens and closes.
					core.View{Ref: panels, Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
						workspacePanels(cx, app, core.View{
							Ref:   columns,
							Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
							Children: []core.Node{
								ui.ResizablePanelGroup{
									TestID:      "workspace-columns",
									Axis:        base.Horizontal,
									HandleLabel: locales.WorkspaceResizePanes(cx),
									Style:       core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
									OnLayout: func(b core.Bounds) {
										rowWidth.Set(b.Size.Width)
										rowHeight.Set(b.Size.Height)
									},
									Panels: []base.ResizablePanel{
										{
											MinSize: 220,
											Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
											Children: []core.Node{
												windowPart(&app.Shell.Parts.Main,
													core.Show{When: details, Then: func(cx *core.Scope) core.Node { return documentTabs(cx, app, conversation) }},
													splitDropTarget(cx, app, app.ActivePane.Get, paneSwitch(app, app.ActivePane.Get, true, renderPane)),
													// The attention slot, the tray and the composer stay under whichever pane shows.
													ComposerDock(cx, app, conv, func() bool {
														return app.ActivePane.Get() == state.PaneChat || details() || v.Message == nil || v.Message()
													},
														func() bool { return true }, rowHeight.Get)),
											},
										},
										{
											TestID:  "split-pane-host",
											MinSize: 220,
											// The workspace remembers the split's share of the row, so it keeps its proportion as the window resizes.
											Size: func() core.Points {
												return core.Points(app.SplitRatio.Get()) * rowWidth.Get()
											},
											OnResize: func(size core.Points) {
												if w := rowWidth.GetUntracked(); w > 0 {
													app.SplitRatio.Set(float64(size / w))
												}
											},
											OnReset: func() { app.SplitRatio.Set(0) },
											Visible: func() bool { return app.SplitPane.Get() != "" },
											Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
												app.SplitPane.Get()
												app.SplitSessionID.Get()
												app.SideChatID.Get()
											})},
											Children: []core.Node{
												windowPart(&app.Shell.Parts.Beside.View, besideTabs(cx, app), paneSwitch(app, app.SplitPane.Get, false, renderPane)),
											},
										},
										{
											TestID:  "desktop-explorer-panel",
											Size:    func() core.Points { return 256 },
											MinSize: 180,
											MaxSize: 440,
											Visible: func() bool { return !explorerSheet() && app.ExplorerOpen.Get() },
											Style:   core.Style{MinHeight: core.Pt(0)},
											Children: []core.Node{
												windowPart(&app.Shell.Parts.Files.View, explorer.View{App: app, FullWidth: true, WithStripe: !app.Workbench()}),
											},
										},
									},
								},
							},
						}),
						core.Show{When: func() bool {
							return details() && toolRailVisible(cx, app)
						}, Then: func(cx *core.Scope) core.Node { return desktopToolRail(cx, app) }},
						core.Show{When: func() bool { return !app.Workbench() && (details() || app.ExplorerOpen.Get()) }, Then: func(cx *core.Scope) core.Node { return explorer.ToolStripe(cx, app) }},
					}},

					// Keep the sheet mounted while it animates out. NSGo mounts the content only while the sheet is visible.
					core.Show{When: explorerSheet, Then: func(cx *core.Scope) core.Node { return filesSheet(cx, app) }},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return welcomeHero(cx, app)
		},
	}
}

// windowPart holds a part of the window that F6 reaches (state.WindowParts).
func windowPart(view *core.Ref, children ...core.Node) core.Node {
	return core.View{Ref: view, Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: children}
}

// filesSheet is the Explorer over a window without room for its panel.
func filesSheet(cx *core.Scope, app *state.AppState) core.Node {
	return motion.Sheet{
		TestID:       "compact-explorer-sheet",
		Open:         app.ExplorerOpen.Get,
		CloseOnSwipe: true,
		Label:        locales.ExplorerToggle(cx),
		OnClose:      func() { app.ExplorerOpen.Set(false) },
		Style:        core.Style{Height: core.Pct(72), Padding: core.All(core.Zero)},
		Children: []core.Node{
			explorer.View{App: app, FullWidth: true, OnNavigate: func() { app.ExplorerOpen.Set(false) }},
		},
	}
}

// perWorkspace builds a tool again for every workspace chosen, so what was typed or loaded for one never shows, or is sent, for another. The view around it is named by the workspace, or the new tool would take the scroll offset, the focus and the typed text of the last one's native views.
func perWorkspace(app *state.AppState, build func(*core.Scope, *state.AppState) core.Node) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		id := app.SelectedWorkspaceID.Get()
		return core.View{TestID: "tool-of-" + id, Style: ui.FillRest, Children: []core.Node{core.Untracked(cx, func() core.Node { return build(cx, app) })}}
	})
}

// toolPane is one of the workspace's tools. The chats keep a conversation of their own.
func toolPane(cx *core.Scope, app *state.AppState, kind state.PaneKind) core.Node {
	switch kind {
	case state.PaneTerminal:
		return terminalPane(cx, app, false)
	case state.PaneEditor:
		return editorPane(cx, app)
	case state.PaneDiff:
		return repositoriesOr(cx, app, "pane-diff", diffPane)
	case state.PaneGit:
		return repositoriesOr(cx, app, "pane-git", func(_ *core.Scope, app *state.AppState) core.Node { return perWorkspace(app, gitPane) })
	case state.PaneBrowser:
		return BrowserPane(cx, app)
	case state.PaneScripts:
		return perWorkspace(app, scriptsPane)
	case state.PaneDeploy:
		return workspace.DeployPane(cx, app)
	case state.PaneCanvas:
		return workspace.CanvasPane(cx, app)
	}
	return design.Pane(cx, app)
}

// paneTab uses an underline for the fixed text tabs and a selection fill for closable tool tabs.
// paneSwitch shows the active pane. main is the one beside which the split opens.
func paneSwitch(app *state.AppState, active func() state.PaneKind, main bool, build func(state.PaneKind) core.Node) core.Node {
	kinds := []state.PaneKind{
		state.PaneChat,
		state.PaneTerminal,
		state.PaneEditor,
		state.PaneDiff,
		state.PaneGit,
		state.PaneBrowser,
		state.PaneScripts,
		state.PaneDesign,
		state.PaneRepository,
		state.PaneDeploy,
		state.PaneCanvas,
		state.PaneSideChat,
		state.PaneSessionChat,
	}
	nodes := make([]core.Node, 0, len(kinds))
	for _, k := range kinds {
		kind := k
		if kind == state.PaneBrowser {
			nodes = append(nodes, browserSwitch(app, active, main, build))
			continue
		}
		nodes = append(nodes, core.Show{
			When: func() bool { return active() == kind },
			Then: func(*core.Scope) core.Node { return build(kind) },
		})
	}
	return core.Group(nodes)
}

// browserSwitch shows the browser like every other pane, but keeps it hidden under another one while a page still delivers a file, which would end with the page. The main one also keeps it while a session works in it, and until the pages seen last have been out of sight for long (BrowserState.Awake).
func browserSwitch(app *state.AppState, active func() state.PaneKind, main bool, build func(state.PaneKind) core.Node) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		shown := func() bool { return active() == state.PaneBrowser }
		if main {
			cx.Cleanup(app.Browser.KeepPages())
		}
		was := false
		held := core.NewMemo(cx, func() bool {
			elsewhere := app.ActivePane.Get() == state.PaneBrowser || app.SplitPane.Get() == state.PaneBrowser
			downloading := app.Browser.Downloading()
			// The split keeps its own pages until their files have arrived.
			inUse := main && app.Browser.InUse() && (was || !downloading)
			seen := main && was && app.Browser.PagesRun()
			was = shown() || !elsewhere && (was && downloading || inUse || seen)
			return was
		})
		return core.Show{When: held.Get, Then: func(*core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				StyleFunc: func() core.Style {
					if !shown() {
						// The pages keep their size: a session can click only what has one.
						return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Visibility: core.VisibilityHidden}
					}
					return core.Style{}
				},
				Children: []core.Node{build(state.PaneBrowser)},
			}
		}}
	})
}

func welcomeHero(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "welcome-screen",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					FlexGrow:       1,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Padding:        core.All(32),
					Gap:            14,
				},
				Children: []core.Node{
					theme.KajiMark{Size: 52, TestID: "welcome-brand-mark"},
					theme.Textf(func() string { return locales.WelcomeTitle(cx, core.App().Name) }, 22, ui.Medium, colors.Text),
					core.View{
						Style: core.Style{MaxWidth: core.Pt(460)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.WelcomeSubtitle(cx) },
								Style:       core.Style{FontSize: 14, TextAlign: core.TextAlignCenter},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 10, Margin: core.Edges{Top: 8}},
						Children: []core.Node{
							motion.Action{
								TestID:   "welcome-open-project",
								TextFunc: func() string { return locales.WelcomeGetStarted(cx) },
								Icon:     lucide.FolderOpen,
								Variant:  ui.ButtonPrimary,
								OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
							},
							motion.Action{
								TestID:   "welcome-start-demo",
								TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
								Icon:     lucide.Sparkles,
								Variant:  ui.ButtonSecondary,
								OnPress:  func() { app.CreateDemoWorkspace() },
							},
						},
					},
				},
			},
		},
	}
}

// tabContextMenu wraps a tab in Paseo's tab menu: close, close others, close to the left and to the right (workspace-tabs/close/internal/bulk.ts), plus any extra items. kept reports whether the tab cannot be closed now, nil for one that always can.
func tabContextMenu(cx *core.Scope, trigger core.Node, testID string, kept func() bool, closeTab func(), closeSide func(side string), extra ...core.Node) core.Node {
	items := []core.Node{
		motion.MenuItem{TestID: testID + "-close", TextFunc: func() string { return locales.ShellCloseTab(cx) }, Icon: lucide.X, Disabled: kept, OnSelect: closeTab},
		motion.MenuItem{TestID: testID + "-close-others", TextFunc: func() string { return locales.ShellCloseOthers(cx) }, OnSelect: func() { closeSide("others") }},
		motion.MenuItem{TestID: testID + "-close-left", TextFunc: func() string { return locales.ShellCloseLeft(cx) }, Icon: lucide.ArrowLeftToLine, OnSelect: func() { closeSide("left") }},
		motion.MenuItem{TestID: testID + "-close-right", TextFunc: func() string { return locales.ShellCloseRight(cx) }, Icon: lucide.ArrowRightToLine, OnSelect: func() { closeSide("right") }},
	}
	return ui.ContextMenu{Trigger: trigger, Children: append(items, extra...)}
}

// ChangesPane renders the selected workspace's repository review without the editor's tabs.
func ChangesPane(cx *core.Scope, app *state.AppState) core.Node {
	return toolPane(cx, app, state.PaneDiff)
}
