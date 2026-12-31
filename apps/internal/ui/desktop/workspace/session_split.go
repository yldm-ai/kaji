package workspace

import (
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// splitDropEdge is the width of the strip along the chat's right edge where a dragged sidebar row opens in the split.
const splitDropEdge core.Points = 48

// sessionSplitPane shows another session's chat beside the main one (Alma split panes): the same transcript, goal chip and queue as the main chat, for the session SplitSessionID names, with a composer of its own. What it waits for shows in the attention slot over the main composer (state.AttentionSlotState). Its header offers Swap, Open in main view and Ungroup.
func sessionSplitPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	convState := chat.NewConversationState(cx)
	sessionID := app.SplitSessionID.Get
	conversation := workspace.NewSessionConversation(cx, app, sessionID, convState)
	conversation.Reading.Follow(cx, "split", func() bool { return app.ActiveNav.Get() == state.NavWorkspace })
	conversation.FollowPromptKeys(cx, state.ChatPaneSplit)
	workspace.TranslateArrivals(cx, conversation, nil)
	composerFocused := core.NewSignal(cx, false)
	editor, dock := &core.Ref{}, &core.Ref{}
	workspace.FocusJoinedDraft(cx, app, state.ChatPaneSplit, editor, app.SplitDraft.Get)
	// The chat written in last gets what the user types while nothing has the keyboard, as in ComposerDock.
	cx.Effect(func() {
		if !app.PaneOpen(state.PaneDiff) && app.FocusedChatPane.Get() == state.ChatPaneSplit {
			cx.FocusOnTyping(editor)
		}
	})

	title := func() string {
		if a := conversation.Session(); a != nil {
			return reviewdata.NonEmpty(a.Title, a.ID)
		}
		return ""
	}
	// The workspace is named only when it is not the one around the split.
	workspaceTitle := func() string {
		a := conversation.Session()
		if a == nil || a.WorkspaceID == app.SelectedWorkspaceID.Get() {
			return ""
		}
		ws := app.Workspaces.Get()
		for i := range ws {
			if ws[i].ID == a.WorkspaceID {
				return ws[i].Title
			}
		}
		return ""
	}
	uploads := func() []state.ComposerUpload { return app.Chat.SessionUploads(sessionID()) }
	large := workspace.NewLargeEditor(cx, app.SplitDraft.Get, sessionID)
	height := core.NewSignal(cx, core.Points(0))
	large.In(height.Get)
	reserve := reserveToastRoom(cx, app, state.ChatPaneSplit, dock, height.Get)
	send := func() { app.SendSplitPrompt(app.SplitDraft.GetUntracked()) }
	placeholder := func() string {
		if conversation.Running() {
			return runningPlaceholder(cx, app, conversation.Session().Provider)
		}
		return locales.SessionSplitPlaceholder(cx)
	}

	type splitProvider struct {
		present  bool
		provider string
	}
	provider := core.NewMemo(cx, func() splitProvider {
		if a := conversation.Session(); a != nil {
			return splitProvider{present: true, provider: a.Provider}
		}
		return splitProvider{}
	}).Get
	pane := &core.Ref{}
	return core.View{
		Ref:      pane,
		TestID:   "pane-session-split",
		OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) },
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			findKey(app, state.ChatPaneSplit, pane, convState),
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
					Height:     core.Pt(tabStripHeight(app)),
					Padding:    core.Symmetric(0, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						p := provider()
						if !p.present {
							return nil
						}
						return theme.ProviderMark{Provider: p.provider, Extends: app.ProviderExtends(p.provider), Size: 14}
					}),
					core.View{
						Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							bucket := ""
							if a := conversation.Session(); a != nil {
								bucket = protocol.SessionStateBucket(*a)
							}
							return core.Style{Background: theme.StateBucketDot(bucket, cx.Dark(), colors.Faint())}
						},
					},
					core.Text{
						TestID:      "session-split-title",
						ContentFunc: title,
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.Show{
						When: func() bool { return workspaceTitle() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "session-split-workspace",
								ContentFunc: workspaceTitle,
								MaxLines:    1,
								Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(2), MinWidth: core.Pt(0)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							}
						},
					},
					core.View{Style: core.Style{FlexGrow: 1}},
					motion.IconButton{
						TestID:    "session-split-swap",
						Icon:      lucide.ArrowLeftRight,
						Size:      26,
						LabelFunc: func() string { return locales.SessionSplitSwap(cx) },
						OnPress:   app.SwapSessionSplit,
					},
					motion.IconButton{
						TestID:    "session-split-open-main",
						Icon:      lucide.Maximize2,
						Size:      26,
						LabelFunc: func() string { return locales.SessionSplitOpenMain(cx) },
						OnPress:   app.OpenSessionSplitInMain,
					},
					motion.IconButton{
						TestID:    "session-split-ungroup",
						Icon:      lucide.X,
						Size:      26,
						LabelFunc: func() string { return locales.SessionSplitUngroup(cx) },
						OnPress:   app.CloseSessionSplit,
					},
				},
			},
			conversation.Viewport(cx, "session-split-conversation", app.Chat.ColumnWidth(640), func(cx *core.Scope) core.Node {
				return core.View{
					Style:    core.Style{Padding: core.Symmetric(16, 16)},
					Children: []core.Node{theme.Textf(func() string { return locales.SessionSplitEmpty(cx) }, 12.5, ui.Regular, colors.Muted)},
				}
			}, func() bool { return false }),
			outboxDrawer(cx, app, func() []state.OutboxEntry { return app.Outbox.ForSession(sessionID()) }),
			sessionQueueDrawer(cx, app, sessionID),
			core.View{
				Ref: dock,
				OnLayout: func(b core.Bounds) {
					large.Dock(b)
					reserve()
				},
				Style: core.Style{Padding: core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12}, FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					goalChip(cx, app, sessionID),
					splitLoops(cx, app, sessionID),
					shipChip(cx, app, sessionID),
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(640)},
						// Focus anywhere in the composer makes the split the focused chat pane; the composer shortcuts follow its editor's focus, as in chatPane.
						OnFocusIn: func() { app.FocusedChatPane.Set(state.ChatPaneSplit) },
						Children: []core.Node{
							queueRecovery(cx, app, sessionID),
							messageHeld(cx, app, sessionID),
							messageEditing(cx, app, sessionID),
							chatRecipient(cx, app, sessionID, "split"),
							workspace.PromptImprovement{App: app, Pane: state.ChatPaneSplit}.Line(cx),
							core.Show{
								When: composerFocused.Get,
								Then: func(cx *core.Scope) core.Node {
									return shortcuts.ComposerBindings(app, func(id string) { runSplitComposerAction(app, id) })
								},
							},
							workspace.AttachmentUndoKey(composerFocused.Get, app.SplitUndo()),
							large.Escape(composerFocused.Get),
							large.ResizeHandle(cx, app, "session-split-resize", editor),
							chat.Composer{
								TestID:             "session-split-composer",
								Ref:                editor,
								OnFocus:            func() { composerFocused.Set(true) },
								OnBlur:             func() { composerFocused.Set(false) },
								OnPaste:            app.AttachSplitPasted,
								State:              convState,
								Draft:              app.SplitDraft.Get,
								OnDraftChange:      large.Typed(app.SplitDraft.Set),
								EditorHeight:       large.Height(cx),
								ContinueLists:      true,
								SubmitBehaviorFunc: large.ReturnKey(cx, app),
								LabelFunc:          func() string { return locales.SessionSplitPlaceholder(cx) },
								PlaceholderFunc:    placeholder,
								SendLabelFunc:      func() string { return locales.SessionSend(cx) },
								StopLabelFunc:      func() string { return locales.SessionStop(cx) },
								Running:            conversation.Running,
								SendDisabled:       func() bool { return app.Chat.SendBlocked(sessionID()) },
								OnSend:             send,
								OnStop:             app.StopSplitSession,
								Trailing:           func(cx *core.Scope) core.Node { return large.Button(cx, "session-split-large", editor) },
								HasAttachments:     func() bool { return len(app.SplitAttachments.Get()) > 0 || len(uploads()) > 0 },
								Attachments: func(cx *core.Scope) core.Node {
									return workspace.ComposerAttachments(cx, "split-attachments", func() int { return len(app.SplitAttachments.Get()) + len(uploads()) },
										core.Each(app.SplitAttachments.Get, func(a protocol.SessionAttachment) string {
											return app.SplitSessionID.GetUntracked() + " " + state.AttachmentKey(a)
										},
											func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
												cwd := ""
												if a := core.Untracked(cx, app.SplitSession); a != nil {
													cwd = a.Cwd
												}
												return workspace.ComposerAttachmentChip(cx, app, cwd, item(), func() { app.MarkUpSplitPicture(item()) }, func() {
													app.RemoveSplitAttachment(item())
													editor.Focus()
												})
											}),
										workspace.UploadChips(app, uploads))
								},
								OnDropFiles: func(uris []string) { app.AttachSplitFiles(state.CardFilesAt(uris)) },
							},
						},
					},
				},
			},
		},
	}
}

// runSplitComposerAction performs a composer shortcut in the split composer: stash and steer act on its draft; starting a new session belongs to the main composer.
func runSplitComposerAction(app *state.AppState, id string) {
	switch id {
	case "composer.stash":
		app.Chat.StashSplitComposer()
	case "composer.send.alternate":
		app.SteerSplitPrompt(app.SplitDraft.GetUntracked())
	}
}

// openInSplitItem is a session's "Open in split" menu item, hidden for the session on screen; on compact windows, which have no split, it opens the session.
func openInSplitItem(cx *core.Scope, app *state.AppState, testID string, sessionID func() string) core.Node {
	return core.Show{
		When: func() bool { return app.CanOpenSessionSplit(sessionID()) },
		Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   testID,
				Icon:     lucide.Columns2,
				TextFunc: func() string { return locales.SessionSplitOpen(cx) },
				OnSelect: func() { app.OpenSessionSplit(sessionID()) },
			}
		},
	}
}

// splitDragOf reads what a drag carries towards the split: a sidebar row's drag (state.SessionRefDrag, which also mentions its session on the composer) opens its workspace there.
func splitDragOf(data any) (state.SessionSplitDrag, bool) {
	switch d := data.(type) {
	case state.SessionSplitDrag:
		return d, true
	case state.SessionRefDrag:
		return state.SessionSplitDrag{WorkspaceID: d.WorkspaceID}, d.WorkspaceID != ""
	}
	return state.SessionSplitDrag{}, false
}

// splitDropTarget wraps the main pane so a sidebar row dropped on its right edge opens in the split (Alma's drag a thread to an edge). The edge strip lights up while a row is over it; elsewhere the pane ignores the drag. The strip itself takes no presses, so the pane's own controls under it keep working.
func splitDropTarget(cx *core.Scope, app *state.AppState, pane func() state.PaneKind, content core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	width := core.NewSignal(cx, core.Points(0))
	over := core.NewSignal(cx, false)
	swap := motion.Swap(cx, func() {
		kind := pane()
		// Desktop keeps the same chat surface when the workspace or session changes. Moving its host would also move the start panel and transcript.
		if app.Workbench() && kind == state.PaneChat {
			return
		}
		app.SelectedWorkspaceID.Get()
		switch kind {
		case state.PaneChat:
			app.SelectedSessionID.Get()
		case state.PaneTerminal:
			app.TerminalTab.Get()
		case state.PaneEditor:
			app.OpenFilePath.Get()
		case state.PaneDiff:
			app.DiffMode.Get()
			app.DiffUnified.Get()
		}
	})
	onEdge := func(e dragdrop.Event) bool { return e.Position.X >= width.GetUntracked()-splitDropEdge }
	return dragdrop.Target{
		View: core.View{
			TestID:   "primary-pane-host",
			Style:    core.Style{Animated: swap, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
			OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
			Children: []core.Node{
				content,
				core.View{
					TestID:        "session-split-drop-zone",
					PointerEvents: core.PointerEventsNone,
					Style:         core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Width: core.Pt(splitDropEdge), ZIndex: 40, BorderWidth: 2, Transition: motion.Feedback},
					StyleFunc: func() core.Style {
						if over.Get() {
							return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent()}
						}
						return core.Style{BorderColor: core.Transparent}
					},
				},
			},
		},
		Accept: func(data any) bool {
			_, ok := splitDragOf(data)
			return ok
		},
		OnMove:  func(e dragdrop.Event) { over.Set(onEdge(e)) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(e dragdrop.Event) {
			over.Set(false)
			if d, ok := splitDragOf(e.Data); ok && onEdge(e) {
				app.DropInSplit(d)
			}
		},
	}
}

// chatRecipient identifies the destination beside each send control when two chats are visible.
func chatRecipient(cx *core.Scope, app *state.AppState, id func() string, pane string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: app.SessionSplitVisible, Then: func(cx *core.Scope) core.Node {
		return core.Text{TestID: "recipient-" + pane, ContentFunc: func() string {
			a := app.Session(id())
			if a == nil {
				return locales.SessionNew(cx)
			}
			for _, w := range app.Workspaces.Get() {
				if w.ID == a.WorkspaceID {
					return w.Title + " / " + reviewdata.NonEmpty(a.Title, a.ID)
				}
			}
			return reviewdata.NonEmpty(a.Title, a.ID)
		}, MaxLines: 1, Style: core.Style{FontSize: 12, Margin: core.Edges{Bottom: 4}}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
	}}
}
