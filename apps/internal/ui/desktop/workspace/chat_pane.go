package workspace

import (
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatPane renders the transcript. On desktop the workspace keeps its conversation and tabs mounted while switching documents.
func chatPane(cx *core.Scope, app *state.AppState, conversation *workspace.SessionConversation) core.Node {
	colors := ui.ColorsOf(cx)
	dropActive := core.NewSignal(cx, false)
	empty := workspace.StandaloneChat.Use(cx)
	if empty == nil {
		empty = func(cx *core.Scope) core.Node { return emptyChatState(cx, app) }
	}
	width := app.Chat.ColumnWidth(760)
	transcript := func(cx *core.Scope) core.Node {
		return conversation.Viewport(cx, "session-conversation", width, empty, func() bool { return true })
	}
	var body core.Node
	if app.Workbench() {
		// A draft can grow downwards as history arrives. Only the message transcript should follow its end.
		body = core.Show{When: func() bool { return conversation.SessionID() == "" }, Then: func(cx *core.Scope) core.Node {
			return core.Scroll{TestID: "session-conversation", Style: ui.FillRest, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Symmetric(22, 20), MinWidth: core.Pt(0), FlexShrink: core.NoShrink}, Children: []core.Node{empty(cx)}},
			}}
		}, Else: transcript}
	} else {
		body = transcript(cx)
	}

	pane := &core.Ref{}
	return core.View{
		Ref:    pane,
		TestID: "pane-chat",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnFileDragEnter: func() {
			dropActive.Set(true)
		},
		OnFileDragLeave: func() {
			dropActive.Set(false)
		},
		OnFileDrop: func(uris []string) {
			dropActive.Set(false)
			if attached := app.AttachDropped(uris); attached > 0 {
				app.NotifyInfo(locales.ChatFilesAttached(cx, attached))
			}
		},
		Children: []core.Node{
			findKey(app, state.ChatPaneMain, pane, conversation.Conv),
			// File Drop Overlay (shown while dragging files over the Chat pane)
			core.Show{
				When: dropActive.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "chat-file-drop-overlay",
						Style: core.Style{
							Position:       core.Absolute,
							Top:            core.Pt(10),
							Right:          core.Pt(10),
							Bottom:         core.Pt(10),
							Left:           core.Pt(10),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							CornerRadius:   12,
							BorderWidth:    2,
							Gap:            8,
							ZIndex:         30,
							Opacity:        core.Alpha(0.95),
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:  colors.Raised(),
								BorderColor: colors.Accent(),
							}
						},
						Children: []core.Node{
							theme.Icon(lucide.Upload, 28, colors.Accent),
							theme.Textf(func() string { return locales.ChatDropFilesTitle(cx) }, 15, ui.Semibold, colors.Text),
							theme.Textf(func() string { return locales.ChatDropFilesHint(cx) }, 12.5, ui.Regular, colors.Muted),
						},
					}
				},
			},
			// Child sessions link back to their parent and can detach; the parent's subagents live in the composer track.
			subagentParentCallout(cx, app),
			providerFallbackCallout(cx, app),
			sessionFolderCallout(cx, app),
			sessionArchivedCallout(cx, app),
			sessionNeedsCallout(cx, app),

			// Conversation viewport
			body,

			// Where the session stands, for a user who comes back to it
			sessionRecap(cx, app),

			// Review findings of a session under review
			reviewRunBar(cx, app),
		},
	}
}

// ComposerDock is the dock at the bottom of the workspace: the attention slot while slotShown, the tray of what goes on without the user, and the selected session's composer, over conv's transcript when it stands over one (nil for none). A sent draft denies the permission on show in the slot with the draft as the reason, as its placeholder says. room is the height of the column it closes.
func ComposerDock(cx *core.Scope, app *state.AppState, conv *chat.ConversationState, writing, slotShown func() bool, room func() core.Points) core.Node {
	timeline := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if id := app.SelectedSessionID.Get(); id != "" {
			return app.TimelineSignal(id).Get()
		}
		return nil
	}, nil)
	isRunning := func() bool {
		ag := app.SelectedSession()
		return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
	}
	composerFocused := core.NewSignal(cx, false)
	editor, dock := &core.Ref{}, &core.Ref{}
	reserve := reserveToastRoom(cx, app, state.ChatPaneMain, dock, room)
	// The composer takes the keyboard back when the attention slot hands it over.
	cx.Effect(func() {
		if app.Shell.FocusComposer.Get() {
			cx.Untrack(func() {
				app.Shell.FocusComposer.Set(false)
				editor.Focus()
			})
		}
	})
	workspace.FocusJoinedDraft(cx, app, state.ChatPaneMain, editor, app.ComposerDraft.Get)
	// What the user types while nothing has the keyboard, as after a click on the transcript, goes to the composer, whichever pane is open beside it. Only Review has letters for keys of its own (j, k, n, p) while nothing has the keyboard, which would swallow a part of what is typed.
	cx.Effect(func() {
		if !app.PaneOpen(state.PaneDiff) && (app.FocusedChatPane.Get() != state.ChatPaneSplit || !app.SessionSplitVisible()) {
			cx.FocusOnTyping(editor)
		}
	})
	// The composer stays under every pane; another pane taking the main view takes the keyboard from it, so that pane's keys (Review's j, k and mod+enter) work at once.
	cx.Effect(func() {
		if app.ActivePane.Get() != state.PaneChat {
			cx.Untrack(func() {
				if editor.HoldsFocus() {
					editor.Blur()
				}
			})
		}
	})
	cx.Cleanup(app.EndDictation)
	large := workspace.NewLargeEditor(cx, app.ComposerDraft.Get, func() string {
		return app.ActiveHostID.Get() + "\x00" + app.SelectedWorkspaceID.Get() + "\x00" + app.SelectedSessionID.Get()
	})
	large.In(room)
	triggers := workspace.ComposerTriggers(cx, app)
	// "#" lists the forge's items, which a list asks for once per query, so they load when the composer takes the focus over a checkout with a forge, again once they are a minute old, rather than on each keystroke.
	cx.Effect(func() {
		if composerFocused.Get() && app.CurrentForge() != nil {
			app.EnsureForgeItems()
		}
	})
	// "/" also lists the board cards to run while a session is on screen: the project's boards load the first time the composer takes the focus, as loading them creates the default board, and board.changed events keep them current after that.
	cx.Effect(func() {
		if !composerFocused.Get() || app.SelectedSessionID.Get() == "" || app.SelectedWorkspaceID.Get() == "" {
			return
		}
		cx.Untrack(func() {
			if ws := app.SelectedWorkspace(); ws != nil && ws.ProjectID != "" && app.Boards.Boards(ws.ProjectID) == nil {
				app.Boards.Load(ws.ProjectID)
			}
		})
	})
	placeholder := func() string {
		if app.Slot.DeniesOnSend() {
			return locales.AttentionDenyPlaceholder(cx)
		}
		if isRunning() {
			return runningPlaceholder(cx, app, app.SelectedSession().Provider)
		}
		return locales.ComposerPlaceholder(cx)
	}
	insets := core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12}
	if app.Workbench() {
		insets = core.Edges{Right: 20, Bottom: 9, Left: 20}
	}
	return core.View{
		Ref: dock,
		OnLayout: func(b core.Bounds) {
			large.Dock(b)
			reserve()
		},
		Style: core.Style{
			Padding:    insets,
			FlexShrink: core.NoShrink,
			AlignItems: core.AlignCenter,
			Gap:        6,
		},
		Children: []core.Node{
			// The composer stays under every pane, and finds in the chat only while that shows.
			core.Show{
				When: func() bool {
					return app.ActivePane.Get() == state.PaneChat || app.SplitPane.Get() == state.PaneChat
				},
				Then: func(*core.Scope) core.Node { return shortcuts.BindWithin(app, "pane.find", dock, conv.OpenSearch) },
			},
			core.Show{When: slotShown, Then: func(cx *core.Scope) core.Node { return AttentionSlot(cx, app) }},
			composerTray(cx, app, dock, timeline.Get),
			composerDropTarget(cx, app, core.View{
				StyleFunc: func() core.Style {
					if !writing() || app.ActivePane.Get() == state.PaneDesign {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{}
				},
				Style: core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(760)},
				// Focus anywhere in the composer, its accessories included, makes this the focused chat pane; the composer's own keys, Up and Down recall over an empty or recalled draft among them, follow its editor's focus.
				OnFocusIn: func() { app.FocusedChatPane.Set(state.ChatPaneMain) },
				Children: []core.Node{
					queueRecovery(cx, app, app.SelectedSessionID.Get),
					messageHeld(cx, app, app.SelectedSessionID.Get),
					messageEditing(cx, app, app.SelectedSessionID.Get),
					chatRecipient(cx, app, app.SelectedSessionID.Get, "main"),
					workspace.PromptImprovement{App: app, Pane: state.ChatPaneMain}.Line(cx),
					promptRecall(cx, app, timeline.GetUntracked, composerFocused.Get),
					suggestedReplies(cx, app, composerFocused.Get),
					core.Show{
						When: composerFocused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ComposerBindings(app, func(id string) { workspace.RunComposerAction(app, id) })
						},
					},
					workspace.AttachmentUndoKey(composerFocused.Get, app.ComposerUndo()),
					large.Escape(composerFocused.Get),
					large.ResizeHandle(cx, app, "composer-resize", editor),
					writingDesk(cx, app, large, editor, chat.Composer{
						TestID:             "session-composer",
						Ref:                editor,
						OnFocus:            func() { composerFocused.Set(true) },
						OnBlur:             func() { composerFocused.Set(false) },
						OnPaste:            app.AttachPasted,
						State:              conv,
						Draft:              app.ComposerDraft.Get,
						OnDraftChange:      large.Typed(app.UpdateComposerDraft),
						EditorHeight:       large.Height(cx),
						ContinueLists:      true,
						SubmitBehaviorFunc: large.ReturnKey(cx, app),
						LabelFunc:          func() string { return locales.ComposerPlaceholder(cx) },
						PlaceholderFunc:    placeholder,
						SendLabelFunc:      func() string { return locales.SessionSend(cx) },
						StopLabelFunc:      func() string { return locales.SessionStop(cx) },
						Running:            isRunning,
						SendDisabled:       func() bool { return app.SelectedSessionMoved() || app.Chat.SendBlocked(app.SelectedSessionID.Get()) },
						OnSend: func() {
							if draft := app.ComposerDraft.GetUntracked(); !app.Slot.DenyWithReason(draft) {
								app.SendPrompt(draft)
							}
						},
						OnStop:         app.StopActiveSession,
						HasAttachments: func() bool { return len(app.PendingAttachments.Get()) > 0 || len(app.Chat.Uploads()) > 0 },
						Attachments: func(cx *core.Scope) core.Node {
							chips := workspace.ComposerAttachments(cx, "session-attachments", func() int { return len(app.PendingAttachments.Get()) + len(app.Chat.Uploads()) },
								// Files of one name have one path in every workspace, so the key says whose draft the picture is in.
								core.Each(app.PendingAttachments.Get, func(a protocol.SessionAttachment) string {
									return app.Chat.ActiveDraftKey() + " " + state.AttachmentKey(a)
								},
									func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
										cwd := ""
										if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
											cwd = ws.Cwd
										}
										return workspace.ComposerAttachmentChip(cx, app, cwd, item(), func() { app.MarkUpComposerPicture(item()) }, func() {
											app.RemovePendingAttachment(item())
											editor.Focus()
										})
									}),
								workspace.UploadChips(app, app.Chat.Uploads))
							return core.View{Style: core.Style{Width: core.Pct(100), Gap: 4}, Children: []core.Node{chips, workspace.PicturesUnseen(cx, app, app.PendingAttachments.Get)}}
						},
						OnDropFiles: func(uris []string) { app.AttachDropped(uris) },
						Triggers:    triggers,
						Accessory: func(cx *core.Scope) core.Node {
							return composerAccessories(cx, app, editor)
						},
						Trailing: func(cx *core.Scope) core.Node {
							return core.Group{large.Button(cx, "composer-large", editor), composerTrailing(cx, app)}
						},
					}),
				},
			}),
		},
	}
}

// promptRecall has Up and Down go through the prompts already sent from an empty composer while it holds the focus.
func promptRecall(cx *core.Scope, app *state.AppState, timeline func() []protocol.TimelineRow, focused func() bool) core.Node {
	var recall chatview.Recall
	cx.Effect(func() {
		app.SelectedSessionID.Get()
		recall.Reset()
	})
	key := func(up bool) {
		text, ok := recall.Key(up, app.ComposerDraft.GetUntracked(), func() []string { return chatview.SentMessages(timeline()) })
		if ok {
			app.ComposerDraft.Set(text)
		}
	}
	return core.Show{
		When: func() bool { return focused() && recall.Active(app.ComposerDraft.Get()) },
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() { key(true) })
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways}, func() { key(false) })
			return core.View{}
		},
	}
}

func emptyChatState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// The example prompts drive the demo provider's scripted turns, so only a demo agent offers them; any other session offers the latest saved prompts.
	demo := func() bool {
		if a := app.SelectedSession(); a != nil {
			return a.Provider == "demo"
		}
		return app.ComposerProvider.Get() == "demo"
	}
	examples := workspace.DemoPrompts(cx)
	variant := ui.ButtonOutline
	if app.Workbench() {
		variant = ui.ButtonSecondary
	}
	exampleChips := make([]core.Node, 0, len(examples))
	for i, ex := range examples {
		e := ex
		exampleChips = append(exampleChips, motion.Action{
			Icon:     []func() *core.SVG{lucide.FolderOpen, lucide.GitBranch, lucide.KeyRound}[i],
			TextFunc: e.Label,
			Variant:  variant,
			Size:     ui.SizeSmall,
			OnPress:  func() { app.SendPrompt(e.Prompt) },
		})
	}
	chipRow := core.Style{Gap: 10, Margin: core.Edges{Top: 10}, MinWidth: core.Pt(208)}
	if app.Workbench() {
		chipRow = core.Style{Gap: 6, Width: core.Pct(100), MaxWidth: core.Pt(310), MinWidth: core.Pt(0)}
	}
	suggestions := core.Show{
		When: demo,
		Then: func(cx *core.Scope) core.Node { return core.View{Style: chipRow, Children: exampleChips} },
		Else: func(cx *core.Scope) core.Node {
			return core.View{Style: chipRow, Children: []core.Node{
				core.Each(func() []protocol.SavedPrompt { return app.Prompts.Recent(3) }, func(sp protocol.SavedPrompt) string { return sp.Name },
					func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
						return motion.Action{
							TestID:   "empty-chat-prompt-" + item().Name,
							TextFunc: func() string { return item().DisplayTitle() },
							Icon:     lucide.ScrollText,
							Variant:  variant,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.Prompts.Start(item().Name, state.PromptRun, nil) },
						}
					}),
			}}
		},
	}
	if app.Workbench() {
		return sessionStart(cx, app, suggestions)
	}
	return core.View{
		Style: core.Style{
			Padding:        core.Symmetric(48, 24),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
		},
		Children: []core.Node{
			motion.Miniature("commission", 140, 108),
			theme.Textf(func() string { return locales.SessionNoMessages(cx) }, 16, ui.Medium, colors.Text),
			theme.Textf(func() string { return locales.SessionNoMessagesHint(cx) }, 13, ui.Regular, colors.Muted),
			suggestions,
		},
	}
}

// Align from the top on the first layout. Centering the whole stack moves the title when history or suggestions change.
func sessionStart(cx *core.Scope, app *state.AppState, suggestions core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	folder := func() string {
		if ws := app.SelectedWorkspace(); ws != nil {
			return ws.Cwd
		}
		return ""
	}
	title := func() string {
		if ws := app.SelectedWorkspace(); ws != nil && ws.Title != "" {
			return ws.Title
		}
		return locales.SessionNoMessages(cx)
	}
	branch := func() string {
		if ws := app.SelectedWorkspace(); ws != nil && ws.Branch != ws.Title {
			return ws.Branch
		}
		return ""
	}
	return core.View{
		TestID: "session-start",
		Style:  core.Style{Padding: core.Edges{Top: 42, Left: 4, Right: 4, Bottom: 14}, AlignItems: core.AlignCenter, Gap: 14, MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(476), Gap: 14}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
					theme.KajiMark{Size: 30, TestID: "session-start-mark"},
					core.Text{ContentFunc: title, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 21, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{When: func() bool { return branch() != "" }, Then: func(*core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, Gap: 4, Padding: core.Symmetric(4, 7), CornerRadius: 6, MaxWidth: core.Pct(42), AlignItems: core.AlignCenter}, StyleFunc: theme.Filled(colors.Field), Children: []core.Node{
							theme.Icon(lucide.GitBranch, 13, colors.Muted),
							core.Text{ContentFunc: branch, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)},
						}}
					}},
				}},
				core.Show{When: func() bool { return folder() != "" }, Then: func(*core.Scope) core.Node {
					return motion.Button{TestID: "session-start-copy", LabelFunc: func() string { return locales.ExplorerCopyFullPath(cx) }, Tooltip: core.Text{ContentFunc: folder}, OnPress: func(core.PressEvent) { cx.SetClipboard(folder()) },
						Style:     core.Style{Direction: core.Row, Gap: 7, AlignItems: core.AlignCenter, AlignSelf: core.AlignStart, MaxWidth: core.Pct(100), Padding: core.Symmetric(3, 1), CornerRadius: 4},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							core.Text{TestID: "session-start-folder", ContentFunc: folder, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: 12, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Muted)},
							theme.Icon(lucide.Copy, 13, colors.Muted),
						}}
				}},
				core.Text{ContentFunc: func() string { return locales.SessionNoMessagesHint(cx) }, Style: core.Style{FontSize: 13, LineHeight: 19}, StyleFunc: theme.Colored(colors.Muted)},
				core.Show{When: func() bool {
					return app.DockAvailable() && !app.DockVisible() && app.Shell.ToolShown(state.ToolTerminalDock)
				}, Then: func(cx *core.Scope) core.Node {
					return profilePicker(cx, app, "start-", app.CreateDockTerminal)
				}},
				archivedConversations(cx, app),
			}},
			suggestions,
		},
	}
}

func composerAccessories(cx *core.Scope, app *state.AppState, editor *core.Ref) core.Node {
	insert := func(trigger string) {
		editor.Focus()
		if draft := app.ComposerDraft.GetUntracked(); draft != "" && !strings.HasSuffix(draft, " ") && !strings.HasSuffix(draft, "\n") {
			trigger = " " + trigger
		}
		editor.InsertText(trigger)
	}

	attach := func() {
		cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.ComposerAttach(cx)}, func(files []core.File, err error) {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			app.AttachFiles(state.CardFilesOf(files))
		})
	}
	room := core.NewSignal(cx, core.Points(0))
	return core.View{
		OnLayout: func(b core.Bounds) { room.Set(b.Size.Width) },
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Show{When: func() bool { return app.Workbench() && room.Get() < 420 }, Then: func(cx *core.Scope) core.Node {
				open := core.NewSignal(cx, false)
				action := func(f func()) func() { return func() { open.Set(false); f() } }
				return motion.Menu{TestID: "composer-insert", LabelFunc: func() string { return locales.NavMore(cx) }, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, Placement: core.PlaceTop,
					Face: motion.MenuFace{Style: core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.Plus, 17, ui.ColorsOf(cx).Text)}},
					Children: []core.Node{
						motion.MenuItem{TestID: "btn-attach-file", Icon: lucide.Paperclip, TextFunc: func() string { return locales.ComposerAttach(cx) }, OnSelect: action(attach)},
						motion.MenuItem{TestID: "composer-mention", Icon: lucide.AtSign, TextFunc: func() string { return locales.ComposerSuggestMentions(cx) }, OnSelect: action(func() { insert("@") })},
						motion.MenuItem{TestID: "composer-command", Icon: lucide.Slash, TextFunc: func() string { return locales.ComposerCommands(cx) }, OnSelect: action(func() { insert("/") })},
					},
				}
			}, Else: func(*core.Scope) core.Node {
				return motion.IconButton{TestID: "btn-attach-file", Icon: lucide.Paperclip, Size: 26, LabelFunc: func() string { return locales.ComposerAttach(cx) }, OnPress: attach}
			}},
			core.Show{When: func() bool { return app.Workbench() && room.Get() >= 420 }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					motion.IconButton{TestID: "composer-mention", Icon: lucide.AtSign, Size: 26, IconSize: 15, LabelFunc: func() string { return locales.ComposerSuggestMentions(cx) }, OnPress: func() { insert("@") }},
					motion.IconButton{TestID: "composer-command", Icon: lucide.Slash, Size: 26, IconSize: 15, LabelFunc: func() string { return locales.ComposerCommands(cx) }, OnPress: func() { insert("/") }},
				}
			}},
			workspace.ComposerConfigMenu(cx, app, func() core.Points {
				if app.Workbench() && room.Get() >= 420 {
					return room.Get() - 56
				}
				return room.Get()
			}, nil),
		},
	}
}

// composerTrailing is the microphone, which dictates on a press and opens the voice conversation on a long press, and Send's ▾, both just before Send or Stop.
func composerTrailing(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	recording := app.VoiceRecording.Get
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
		Children: []core.Node{
			ui.Press{
				TestID: "composer-mic",
				LabelFunc: func() string {
					if app.Speech.Phase.Get() == state.VoicePhasePreparing {
						return locales.ActionCancel(cx)
					}
					if recording() {
						return locales.ComposerVoiceStop(cx)
					}
					return locales.ComposerVoice(cx)
				},
				Selected: recording,
				Tooltip: theme.Textf(func() string {
					if status := app.Speech.LocalStatus.Get(); status != "" {
						return status
					}
					return locales.ComposerMicHint(cx)
				}, 12, ui.Regular, colors.Text),
				OnPress:     func() { app.ToggleVoiceDictation(cx) },
				OnLongPress: func() { app.VoiceOverlayOpen.Set(true) },
				Style:       core.Style{Transition: motion.Feedback, Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
				StyleFunc: func() core.Style {
					if recording() {
						return core.Style{Background: colors.Hover()}
					}
					return core.Style{Hover: &core.Style{Background: colors.Hover()}}
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG {
							if recording() {
								return lucide.MicOff()
							}
							return lucide.Mic()
						},
						Style: core.Style{Width: core.Pt(15), Height: core.Pt(15)},
						StyleFunc: func() core.Style {
							if recording() {
								return core.Style{Color: colors.Accent()}
							}
							return core.Style{Color: colors.Text()}
						},
					},
				},
			},
			composerSendMenu(cx, app),
		},
	}
}

// Open conversations have tabs. Closed tabs have their own restore menu.
func archivedConversations(cx *core.Scope, app *state.AppState) core.Node {
	type recent struct {
		id, title, bucket string
		updated           time.Time
	}
	colors := ui.ColorsOf(cx)
	history := workspaceHistory(cx, app)
	rows := core.NewMemoFunc(cx, func() []recent {
		ws := app.SelectedWorkspaceID.Get()
		if ws == "" || app.SelectedSessionID.Get() != "" {
			return nil
		}
		var list []recent
		add := func(s *protocol.SessionSnapshot) {
			if !s.Archived || s.WorkspaceID != ws || s.SideChatOf != "" || s.ParentSessionID != "" {
				return
			}
			list = append(list, recent{s.ID, tabTitle(*s), protocol.SessionStateBucket(*s), s.UpdatedAt})
		}
		sessions := app.Sessions.Get()
		for i := range sessions {
			add(&sessions[i])
		}
		// A refresh retains its last value while loading. Never show another host's result or duplicate a newly restored session.
		if app.ConnStatus.Get() == "connected" && history.State() == core.ResourceReady {
			saved, _ := history.Get()
			for i := range saved {
				s := &saved[i]
				if s.Archived && app.Session(s.ID) == nil {
					add(s)
				}
			}
		}
		slices.SortStableFunc(list, func(a, b recent) int { return b.updated.Compare(a.updated) })
		return list
	}, slices.Equal)
	expanded := core.NewSignal(cx, "")
	opened := func() bool { return expanded.Get() != "" && expanded.Get() == app.SelectedWorkspaceID.Get() }
	visible := func() []recent {
		all := rows.Get()
		if opened() {
			return all
		}
		return all[:min(3, len(all))]
	}
	failed := func() bool { return app.SelectedSessionID.Get() == "" && history.State() == core.ResourceErrored }
	return core.Show{When: func() bool { return len(rows.Get()) > 0 || failed() }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "resume-list", Style: core.Style{Width: core.Pct(100), Gap: 3, Padding: core.Edges{Top: 10}, Borders: core.Edges{Top: 1}}, StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} }, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(2, 10)}, Children: []core.Node{
				theme.Icon(lucide.Clock3, 13, colors.Muted), theme.Textf(func() string { return locales.SidebarArchived(cx) }, 12, ui.Medium, colors.Muted),
				core.View{Style: core.Style{FlexGrow: 1}},
				core.Show{When: failed, Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "resume-retry", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.SearchChatsArchived(cx) + " · " + locales.TimelineSyncRetry(cx) }, OnPress: history.Refetch}
				}},
				core.Show{When: func() bool { return len(rows.Get()) > 3 }, Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "resume-more", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string {
						if opened() {
							return locales.StudioLess(cx)
						}
						return locales.HomeShowMore(cx, len(rows.Get())-3)
					}, OnPress: func() {
						if core.Untracked(cx, opened) {
							expanded.Set("")
						} else {
							expanded.Set(app.SelectedWorkspaceID.GetUntracked())
						}
					}}
				}},
			}},
			core.Each(visible, func(r recent) string { return r.id }, func(cx *core.Scope, item func() recent, _ func() int) core.Node {
				id := item().id
				title := func() string { return item().title }
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)}, Children: []core.Node{
					motion.Button{TestID: "resume-" + id, LabelFunc: title, Tooltip: core.Text{ContentFunc: title}, OnPress: func(core.PressEvent) {
						app.OpenChatMatch(state.ChatMatch{ChatSearchMatch: protocol.ChatSearchMatch{SessionID: id, WorkspaceID: app.SelectedWorkspaceID.GetUntracked(), Archived: true}})
					},
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(7, 10), CornerRadius: 7, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3}, StyleFunc: func() core.Style {
								return core.Style{Background: theme.StateBucketDot(item().bucket, cx.Dark(), colors.Faint())}
							}},
							core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
							theme.Textf(func() string {
								when := item().updated
								if when.IsZero() {
									return ""
								}
								age := app.HostTime(cx.Now()).Sub(when)
								if age > 7*24*time.Hour {
									return when.Local().Format("2006-01-02")
								}
								return shellkit.ShortDuration(max(age, 0))
							}, 11, ui.Regular, colors.Muted),
						}},
				}}
			}),
		}}
	}}
}

// findKey opens the find bar of conv, the conversation of the chat pane named pane, with the app's find key while the keyboard is in the view of ref, and when "Find in pane" runs for it from elsewhere, as from the command center. The other chat of a split and the pane beside the chat take the same key wherever the keyboard is, so without the binding of its own the last of them would get the key.
func findKey(app *state.AppState, pane string, ref *core.Ref, conv *chat.ConversationState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		cx.Cleanup(app.Chat.OnFind(pane, conv.OpenSearch))
		return shortcuts.BindWithin(app, "pane.find", ref, conv.OpenSearch)
	})
}

// ConversationColumn presents the shared transcript and composer without the workbench's pane controls.
func ConversationColumn(cx *core.Scope, app *state.AppState, empty func(*core.Scope) core.Node) core.Node {
	workspace.StandaloneChat.Provide(cx, empty)
	conv := chat.NewConversationState(cx)
	conversation := workspace.NewSessionConversation(cx, app, app.SelectedSessionID.Get, conv)
	visible := func() bool { return app.ActiveNav.Get() != state.NavSettings }
	conversation.Reading.Follow(cx, "main", visible)
	conversation.FollowPromptKeys(cx, state.ChatPaneMain)
	workspace.TranslateArrivals(cx, conversation, nil)
	room := core.NewSignal(cx, core.Points(0))
	return core.View{Style: ui.FillRest, OnLayout: func(b core.Bounds) { room.Set(b.Size.Height) }, Children: []core.Node{
		chatPane(cx, app, conversation),
		ComposerDock(cx, app, conv, visible, visible, room.Get),
	}}
}

// SideChatChanges controls write access for the selected side chat.
func SideChatChanges(cx *core.Scope, app *state.AppState) core.Node {
	return allowChanges(cx, app, app.SelectedSession)
}
