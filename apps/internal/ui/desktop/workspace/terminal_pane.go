package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	shared "github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func workspacePanels(cx *core.Scope, app *state.AppState, body core.Node) core.Node {
	sh := app.Shell
	stretch := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}
	return ui.ResizablePanelGroup{
		TestID: "workspace-rows", Axis: base.Vertical, HandleLabel: locales.WorkspaceResizePanes(cx), Style: stretch,
		Panels: []base.ResizablePanel{
			{MinSize: 240, Style: stretch, Children: []core.Node{body}},
			{TestID: "terminal-dock", MinSize: 130, MaxSize: 520, Size: sh.TerminalHeight.Get, OnResize: sh.TerminalHeight.Set, Visible: app.DockVisible,
				OnReset: func() { sh.TerminalHeight.Set(state.DefaultTerminalHeight) },
				Style:   core.Style{MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{core.Show{When: app.DockVisible, Then: func(cx *core.Scope) core.Node {
					return windowPart(&sh.Parts.Terminals.View, terminalPane(cx, app, true))
				}}},
			},
		},
	}
}

// showTerminals asks for the desk of the selected workspace, starts a shell in a workspace without any, and clears the attention of the terminals on screen. The dock stays on screen from one workspace to another whose terminals show too. A change of the workspace can reach the effects before a dock that goes away, which then no longer shows anything.
func showTerminals(cx *core.Scope, app *state.AppState, dock bool) {
	shown := core.NewMemo(cx, func() string {
		if dock && !app.DockVisible() {
			return ""
		}
		return app.SelectedWorkspaceID.Get()
	})
	cx.Effect(func() {
		if shown.Get() != "" {
			cx.Untrack(app.ShowTerminals)
		}
	})
	cx.Effect(func() {
		if app.TerminalDesk.Get() == nil {
			return
		}
		cx.Untrack(func() {
			if shown.Get() == "" || len(app.Terminals.GetUntracked()) > 0 {
				return
			}
			// A workspace created with a terminal launch target starts that profile's terminal.
			profileID, _ := app.TakeTerminalLaunchProfile()
			app.CreateAndAttachTerminalWithProfile(profileID)
		})
	})

	// Looking at a terminal clears its finished or needs-input attention.
	onScreen := core.NewMemo(cx, func() string {
		var ids []string
		for _, tab := range terminalTabs(app) {
			for _, t := range tab.Terminals {
				if tab.Active {
					ids = append(ids, t.ID)
				}
			}
		}
		return strings.Join(ids, " ")
	})
	cx.Effect(func() {
		ids := strings.Fields(onScreen.Get())
		cx.Untrack(func() {
			for _, id := range ids {
				app.FocusTerminal(id)
			}
		})
	})
	cx.Cleanup(func() { app.FocusedTerminalID.Set("") })
}

// terminalTabs are the desk's tabs (tracked), none before there is a desk.
func terminalTabs(app *state.AppState) []state.TerminalTab {
	if d := app.TerminalDesk.Get(); d != nil {
		return d.Tabs()
	}
	return nil
}

// terminalTabKey names a tab after its first terminal.
func terminalTabKey(t state.TerminalTab) string {
	if len(t.Terminals) > 0 {
		return t.Terminals[0].ID
	}
	return t.ID
}

// terminalPane shows the workspace's terminals in tabs of nested splits, under Kaji's own toolbar, as a pane or in the dock.
func terminalPane(cx *core.Scope, app *state.AppState, dock bool) core.Node {
	colors := ui.ColorsOf(cx)
	renameID := core.NewSignal(cx, "")
	renameDraft := core.NewSignal(cx, "")

	showTerminals(cx, app, dock)

	hasTerminals := core.NewMemo(cx, func() bool { return len(terminalTabs(app)) > 0 })
	do := func(a workspace.Action) func() {
		return func() {
			if d := app.TerminalDesk.GetUntracked(); d != nil {
				d.Do(a)
			}
		}
	}
	rename := func() {
		if d := app.TerminalDesk.GetUntracked(); d != nil {
			if t, ok := d.Focused(); ok {
				renameID.Set(t.ID)
				renameDraft.Set(t.Title)
			}
		}
	}
	instrumentOpen, toggleInstrument := instrumentState(cx)
	tabRoom := core.NewSignal(cx, core.Points(0))
	return core.View{
		TestID: "pane-terminal",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Terminal tabs toolbar
			equipment(cx, app, state.PaneTerminal, instrumentOpen, toggleInstrument, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(4, 10),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						OnLayout:   func(b core.Bounds) { tabRoom.Set(b.Size.Width) },
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.EachFunc(func() []state.TerminalTab { return terminalTabs(app) }, terminalTabKey, state.EqualTerminalTab,
										func(cx *core.Scope, item func() state.TerminalTab, _ func() int) core.Node {
											closeTab := func() {
												if d := app.TerminalDesk.GetUntracked(); d != nil {
													d.CloseTab(core.Untracked(cx, item).ID)
												}
											}
											return core.View{Ref: shownTab(cx, tabRoom.Get, func() bool { return item().Active }), OnAuxClick: middleCloses(closeTab), Children: []core.Node{motion.Button{
												TestID:    "terminal-tab-" + terminalTabKey(core.Untracked(cx, item)),
												LabelFunc: func() string { return item().Title },
												OnPress: func(e core.PressEvent) {
													if d := app.TerminalDesk.GetUntracked(); d != nil {
														d.SelectTab(core.Untracked(cx, item).ID)
														if e.Clicks == 2 {
															rename()
														}
													}
												},
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          6,
													Padding:      core.Symmetric(6, 10),
													CornerRadius: 7,
												},
												StyleFunc: func() core.Style {
													if item().Active {
														return core.Style{Background: colors.Now().Selection, Color: colors.Accent()}
													}
													return core.Style{Color: colors.Muted()}
												},
												Children: []core.Node{
													core.EachFunc(func() []protocol.TerminalInfo { return item().Terminals }, func(t protocol.TerminalInfo) string { return t.ID }, state.EqualTerminalInfo,
														func(cx *core.Scope, t func() protocol.TerminalInfo, _ func() int) core.Node {
															return shared.TerminalActivityDot(cx, t)
														}),
													theme.Icon(lucide.Terminal, 12, theme.Inherited),
													core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(200), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
												},
											}}}
										}),
									motion.IconButton{
										TestID:    "btn-new-terminal",
										LabelFunc: func() string { return locales.TerminalNew(cx) },
										Icon:      lucide.Plus, Size: 28,
										Disabled: app.TerminalStarting,
										OnPress:  app.CreateAndAttachTerminal,
									},
									core.Show{When: func() bool { return hasTerminals.Get() && app.TerminalStarting() }, Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 14} }},
									terminalProfileMenu(cx, app),
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { d := app.TerminalDesk.Get(); return d != nil && d.Selected() },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "btn-terminal-quote",
										TextFunc: func() string { return locales.ComposerQuote(cx) },
										Icon:     lucide.TextQuote,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if d := app.TerminalDesk.GetUntracked(); d != nil {
												d.Quote()
											}
										},
									}
								},
							},
							core.Show{
								When: hasTerminals.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										motion.IconButton{
											TestID:    "btn-terminal-split-right",
											Icon:      lucide.Columns2,
											LabelFunc: func() string { return locales.TerminalSplitRight(cx) },
											OnPress:   do(workspace.SplitRight),
										},
										motion.IconButton{
											TestID:    "btn-terminal-split-down",
											Icon:      lucide.Rows2,
											LabelFunc: func() string { return locales.TerminalSplitDown(cx) },
											OnPress:   do(workspace.SplitDown),
										},
										motion.IconButton{
											TestID:    "btn-terminal-find",
											Icon:      lucide.Search,
											LabelFunc: func() string { return locales.TerminalFind(cx) },
											OnPress:   do(workspace.Find),
										},
										motion.IconButton{
											TestID:    "btn-terminal-rename",
											Icon:      lucide.Pencil,
											LabelFunc: func() string { return locales.TerminalRename(cx) },
											OnPress:   rename,
										},
										motion.IconButton{
											TestID:    "btn-kill-terminal",
											Icon:      lucide.Trash,
											LabelFunc: func() string { return locales.TerminalKill(cx) },
											OnPress:   do(workspace.ClosePane),
										},
									}
								},
							},
							core.Show{When: func() bool { return dock }, Then: func(cx *core.Scope) core.Node {
								return motion.IconButton{TestID: "terminal-dock-hide", Icon: lucide.Minus, LabelFunc: func() string { return locales.TerminalDockHide(cx) }, OnPress: func() { app.Shell.TerminalDock.Set("") }}
							}},
						},
					},
				},
			}),
			terminalRenameDialog(cx, app, renameID, renameDraft),

			core.View{
				TestID: "terminal-viewport",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: hasTerminals.Get,
						Then: func(cx *core.Scope) core.Node { return app.TerminalDesk.GetUntracked().View() },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: app.TerminalStarting,
								Then: func(cx *core.Scope) core.Node {
									return core.View{TestID: "terminal-starting", Style: core.Style{FlexGrow: 1, Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 9}, Children: []core.Node{
										ui.Spinner{Size: 16},
										theme.Textf(func() string { return locales.PaneTerminal(cx) }, 13, ui.Medium, colors.Muted),
									}}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
										Children: []core.Node{motion.Action{
											TestID:   "btn-start-terminal",
											TextFunc: func() string { return locales.TerminalNew(cx) },
											Icon:     lucide.Plus, Variant: ui.ButtonSecondary,
											OnPress: app.CreateAndAttachTerminal,
										}},
									}
								},
							}
						},
					},
				},
			},
		},
	}
}
