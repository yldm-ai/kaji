// Package workspace holds what a workspace shows in every layout: the conversation with its cards and composer, changes and reviews, files and editor, browser, scripts and deploys, as controllers, views and data. It does not know who shows them. The console of the desktop arranges them in apps/internal/ui/desktop/workspace, and the phone in apps/internal/ui/phone/thread.
package workspace

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoPrompt is an example that drives one of the demo provider's scripted turns.
type demoPrompt struct {
	Label  func() string
	Prompt string
}

// StandaloneChat supplies the empty state of a transcript with its own navigation and no tool panes.
var StandaloneChat = core.NewKey[func(*core.Scope) core.Node]("kaji.workspace.standaloneChat", nil)

func plainMessages(cx *core.Scope, app *state.AppState) bool {
	return app.Workbench() || StandaloneChat.Use(cx) != nil
}

func DemoPrompts(cx *core.Scope) []demoPrompt {
	return []demoPrompt{
		{func() string { return locales.ChatDemoPromptInspect(cx) }, "Inspect the files in this workspace and summarize the architecture."},
		{func() string { return locales.ChatDemoPromptDiff(cx) }, "Review the current git changes and call out any risks or missing tests."},
		{func() string { return locales.ChatDemoPromptPermission(cx) }, "Run shell verification check with permission."},
	}
}

// sentChip and sentChipText keep the button of something a sent message carries inside its bubble, however long the name.
var (
	sentChip     = core.Style{MaxWidth: core.Pct(100), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	sentChipText = core.Style{NumberOfLines: 1, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
)

// sentText styles the text of a message the user wrote, with paragraph for its size.
func sentText(look func() theme.MessageLook, paragraph core.Style) func(textview.Part) core.Style {
	return func(p textview.Part) core.Style {
		switch p {
		case textview.PartRoot:
			l := look()
			return core.Style{Color: l.Text, SelectionColor: l.Selection}
		case textview.PartParagraph:
			return paragraph
		}
		return core.Style{}
	}
}

// SentBubble is a message the user wrote where the conversation is small: a side chat and the quick question.
func SentBubble(cx *core.Scope, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	look := func() theme.MessageLook {
		return theme.MessageLookOf(cx, ui.Mix(colors.Background(), colors.Text(), 0.06))
	}
	return core.View{
		Style:     core.Style{MinWidth: core.Pt(0), MaxWidth: core.Pt(540), Padding: core.Edges{Top: 9, Right: 14, Bottom: 8, Left: 14}, Gap: 7, CornerRadius: 12},
		StyleFunc: func() core.Style { l := look(); return core.Style{Background: l.Fill, Color: l.Text} },
		Children:  []core.Node{ui.TextView{DocumentFunc: func() textview.Document { return PlainDocument(text()) }, Selectable: true, StyleOf: sentText(look, core.Style{FontSize: 13.5})}},
	}
}

// sentPicture is a picture a sent message of session sessionID carries, small enough to keep the conversation in view. Pressing it shows the whole picture.
func sentPicture(cx *core.Scope, app *state.AppState, sessionID string, att protocol.SessionAttachment) core.Node {
	return motion.Button{
		TestID:    "sent-picture",
		LabelFunc: func() string { return PictureName(cx, att) },
		OnPress:   func(core.PressEvent) { OpenSentPicture(app, sessionID, att) },
		Style:     core.Style{CornerRadius: 8, Overflow: core.Hidden, FlexShrink: core.NoShrink},
		Children:  []core.Node{HostImage(cx, app, sessionID, att, core.Style{Width: core.Pt(120), Height: core.Pt(80)}, core.Cover)},
	}
}

// OpenSentPicture shows a picture of a message large, with the other pictures of its session.
func OpenSentPicture(app *state.AppState, sessionID string, att protocol.SessionAttachment) {
	app.OpenConversationPicture(sessionID, state.AttachedPicture(att, app.PictureDirectory(sessionID)))
}

func TimelineRowNode(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow, conv *chat.ConversationState, promptRefs map[int64]*core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
	if row.Item.Limit != nil {
		return TurnLimitRow(cx, itemFn)
	}
	if row.Item.Retry != nil {
		return turnRetryNotice(cx, app, row)
	}
	if CostUnknown(row.Item) {
		return costUnknownNotice(cx, app, row.Item)
	}
	if s := row.Item.SubagentStop(); s != nil {
		return remoteStopRow(cx, *s)
	}
	if row.Item.GoOn {
		return wentOnRow(cx)
	}
	if a := row.Item.ChatAnswer; a != nil {
		return chatAnswerRow(cx, *a)
	}
	if row.Item.Handover != nil {
		return modelHandoverRow(cx, app, row.Item)
	}
	switch row.Item.Type {
	case protocol.TimelineUserMessage:
		ref := &core.Ref{}
		seq := row.Sequence
		promptRefs[seq] = ref
		cx.Cleanup(func() {
			if promptRefs[seq] == ref {
				delete(promptRefs, seq)
			}
		})
		promptText := core.NewMemo(cx, func() string { return itemFn().Item.Text })
		hasAttachments := core.NewMemo(cx, func() bool { return len(itemFn().Item.Attachments) > 0 }).Get
		actions, hovered := sentActions(cx, app, sessionID, itemFn), core.NewSignal(cx, false)
		bubble := core.Style{MinWidth: core.Pt(0), FlexShrink: core.Shrink(1), MaxWidth: core.Pt(540), Margin: core.Edges{Top: 5}, Padding: core.Symmetric(10, 14), Gap: 7, CornerRadius: 14, Borders: core.Edges{Right: 3}}
		promptStyle := core.Style{FontSize: 14}
		head := sentHead(cx, app, itemFn, actions, hovered.Get, plainMessages(cx, app))
		var above, below core.Node = head, core.Group{}
		if plainMessages(cx, app) {
			above, below = core.Group{}, head
			promptStyle = core.Style{FontSize: 15, LineHeight: 23}
			bubble.Borders = core.Edges{}
			bubble.MaxWidth = core.Pct(88)
			bubble.CornerRadius = 16
			bubble.Padding = core.Symmetric(12, 16)
		}
		sent := func() theme.MessageLook {
			if plainMessages(cx, app) {
				return theme.MessageLookOf(cx, ui.Mix(colors.Background(), colors.Accent(), 0.10))
			}
			return theme.MessageLookOf(cx, ui.Alpha(colors.Accent(), .12))
		}
		message := chat.Message{
			Outgoing: true,
			Children: []core.Node{
				above,
				// In a row the bubble narrows to the conversation and shortens the names in it. As a column's item it is never narrower than the longest of them.
				core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, AlignSelf: core.AlignStretch, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.View{
						Style: bubble,
						StyleFunc: func() core.Style {
							look := sent()
							if plainMessages(cx, app) {
								return core.Style{Background: look.Fill, Color: look.Text}
							}
							return core.Style{Background: look.Fill, BorderColors: core.EdgeColors{Right: colors.Accent()}, Color: look.Text}
						},
						Children: []core.Node{
							// A TextView, not a Text, so the transcript's find reaches prompts; the prompt shows as written.
							core.Show{
								When: func() bool { return promptText.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return ui.TextView{
										DocumentFunc: func() textview.Document { return PlainDocument(promptText.Get()) },
										Selectable:   true,
										StyleOf:      sentText(sent, promptStyle),
									}
								},
							},
							core.Show{
								When: hasAttachments,
								Then: func(cx *core.Scope) core.Node {
									// The buttons stand on the bubble, not on the page.
									cx.Effect(func() {
										t := theme.PluginMessageTheme(app.PluginTheme.Get(), app.Plugins.Get())
										cx.Untrack(func() { cx.SetTheme(t) })
									})
									return core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 6}},
										Children: []core.Node{
											core.Each(func() []protocol.SessionAttachment { return itemFn().Item.Attachments },
												func(a protocol.SessionAttachment) string { return state.AttachmentKey(a) + a.Name },
												func(cx *core.Scope, aFn func() protocol.SessionAttachment, _ func() int) core.Node {
													att := aFn()
													if att.Type == protocol.AttachmentSessionRef {
														return motion.Action{
															Text:      state.ContextAttachmentLabel(att),
															Icon:      ContextAttachmentIcon(att),
															Variant:   ui.ButtonOutline,
															Size:      ui.SizeSmall,
															Style:     sentChip,
															TextStyle: sentChipText,
															OnPress: func() {
																app.OpenSessionDeepLink(app.SessionRefChipLink(att.Path))
															},
														}
													}
													if protocol.IsContextAttachment(att) {
														return sentQuoteChip(cx, att)
													}
													if protocol.IsForgeAttachment(att) {
														icon := lucide.CircleDot
														if att.Type == protocol.AttachmentForgeChangeRequest {
															icon = lucide.GitPullRequest
														}
														return motion.Action{
															Text:      state.ForgeAttachmentLabel(att),
															Icon:      icon,
															Variant:   ui.ButtonOutline,
															Size:      ui.SizeSmall,
															Style:     sentChip,
															TextStyle: sentChipText,
															OnPress: func() {
																if att.URL != "" {
																	cx.OpenURL(att.URL, nil)
																}
															},
														}
													}
													if state.IsPicture(att) {
														return sentPicture(cx, app, core.Untracked(cx, sessionID), att)
													}
													return motion.Action{
														Text:      reviewdata.NonEmpty(att.Name, protocol.PathName(att.Path)),
														Icon:      lucide.Paperclip,
														Variant:   ui.ButtonOutline,
														Size:      ui.SizeSmall,
														Style:     sentChip,
														TextStyle: sentChipText,
														OnPress: func() {
															aCopy := att
															app.LightboxAttachment.Set(&aCopy)
														},
													}
												}),
										},
									}
								},
							},
						},
					},
				}},
				below,
			},
		}
		menu := make([]core.Node, 0, len(actions))
		for _, a := range actions {
			menu = append(menu, a.menuItem(cx, "message-"))
		}
		return core.View{Ref: ref, TestID: "user-message", OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) }, OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) }, Children: []core.Node{motion.ContextMenu{Trigger: message, Children: menu}}}

	case protocol.TimelineReasoning:
		return chat.Reasoning{
			Conversation: conv,
			Text:         func() string { return itemFn().Item.Text },
			Status: func() chat.Status {
				if itemFn().Item.Streaming {
					return chat.Running
				}
				return chat.Completed
			},
			Label:   func() string { return locales.SessionReasoning(cx) },
			Summary: func() string { return locales.SessionReasoning(cx) },
		}

	case protocol.TimelineAssistantMessage:
		always := func() bool { return true }
		return replyNode(cx, app, sessionID, itemFn, always, always)

	case protocol.TimelineToolCall:
		if e, ok := chatview.EventOf(row); ok && EventText(cx, app, row, e) != "" {
			return eventRow(cx, app, sessionID, itemFn, conv)
		}
		key := core.NewMemo(cx, func() string {
			return app.ActiveHostID.Get() + "/" + sessionID() + "/r:" + strconv.FormatInt(itemFn().Sequence, 10)
		}).Get
		hasOut := core.NewMemo(cx, func() bool { return hasToolOutput(itemFn().Item.Detail) }).Get
		output := func() string { return reviewdata.BesidesEdit(itemFn().Item.Detail) }
		edits := core.NewMemo(cx, func() bool { _, _, ok := reviewdata.ToolEdit(itemFn().Item.Detail); return ok }).Get
		logs := core.NewMemo(cx, func() bool { return output() != "" }).Get
		expanded := core.NewMemo(cx, func() bool { return app.Chat.Disclosure.Get()[key()] && hasOut() }).Get
		toolName := core.NewMemo(cx, func() string { return protocol.ToolLabel(itemFn().Item.ToolName) }).Get
		toolSum := core.NewMemo(cx, func() string { return reviewdata.ToolSummary(itemFn().Item.Detail) }).Get
		subagentID := core.NewMemo(cx, func() string { return reviewdata.ProviderSubagentFor(app, itemFn()) }).Get
		toggle := func(core.PressEvent) {
			if !core.Untracked(cx, hasOut) {
				return
			}
			next := !core.Untracked(cx, expanded)
			setDisclosure(app, core.Untracked(cx, key), next)
			if next {
				pinTurn(app, core.Untracked(cx, sessionID), core.Untracked(cx, itemFn).Sequence)
				conv.StopFollowing()
			}
		}
		return core.View{
			Style: core.Style{
				CornerRadius: 8,
				BorderWidth:  1,
				Overflow:     core.Hidden,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				motion.Button{
					LabelFunc: func() string {
						if status := theme.ToolStatusLabel(cx, itemFn().Item); status != "" {
							return toolName() + ", " + status
						}
						return toolName()
					},
					OnPress: toggle,
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Symmetric(8, 10),
						Gap:            8,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								theme.Icon(reviewdata.ToolIcon(row.Item.Detail), 14, colors.Muted),
								core.Text{
									ContentFunc: toolName,
									MaxLines:    1,
									Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
								core.Text{
									ContentFunc: toolSum,
									MaxLines:    1,
									// The file or the command gives way before the name of the tool.
									Style:     core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1000), MinWidth: core.Pt(0)},
									StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
								},
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
							Children: []core.Node{
								toolWritingCount(cx, itemFn),
								theme.ToolStatusMark(cx, func() protocol.TimelineItem { return itemFn().Item }),
								core.Show{
									When: func() bool { return subagentID() != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID:    "tool-open-subagent",
											Icon:      lucide.Workflow,
											Size:      22,
											LabelFunc: func() string { return locales.ToolOpenSubagent(cx) },
											OnPress: func() {
												r := itemFn()
												if id := reviewdata.ProviderSubagentFor(app, r); id != "" {
													app.OpenSubagentTranscript(r.SessionID, id)
												}
											},
										}
									},
								},
								motion.IconButton{
									TestID:    "tool-inspect-" + strings.ToLower(row.Item.ToolName),
									Icon:      lucide.Maximize2,
									Size:      22,
									LabelFunc: func() string { return locales.ToolInspectTitle(cx) },
									OnPress: func() {
										rCopy := itemFn()
										app.InspectedToolRow.Set(&rCopy)
									},
								},
							},
						},
					},
				},
				toolWriting(cx, app, itemFn),
				reviewdata.ToolPictures(cx, app, itemFn, core.Style{Padding: core.Edges{Left: 10, Right: 10, Bottom: 10}}),
				motion.Reveal{
					When: expanded,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Borders: core.Edges{Top: 1}},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
							},
							Children: []core.Node{
								core.Show{When: edits, Then: func(cx *core.Scope) core.Node {
									return toolDiff(cx, app, func() *protocol.ToolCallDetail { return itemFn().Item.Detail })
								}},
								core.Show{When: logs, Then: func(cx *core.Scope) core.Node {
									return core.View{Style: core.Style{Padding: core.All(10)}, Children: []core.Node{
										SelectableToolLog(cx, app, output, func() bool { return itemFn().Item.ToolStatus == protocol.ToolCallRunning }, conv),
									}}
								}},
							},
						}
					},
				},
			},
		}

	case protocol.TimelineTodo:
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Each(func() []protocol.TodoItem { return itemFn().Item.Todos }, func(t protocol.TodoItem) string { return t.ID },
					func(cx *core.Scope, tItem func() protocol.TodoItem, _ func() int) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								theme.IconOf(func() *core.SVG {
									switch tItem().Status {
									case "completed":
										return lucide.CircleCheck()
									case "in_progress":
										return lucide.CircleDot()
									}
									return lucide.Circle()
								}, 14, func() core.Color {
									switch tItem().Status {
									case "completed":
										return theme.StatusSuccess(cx.Dark())
									case "in_progress":
										return colors.Accent()
									}
									return colors.Muted()
								}),
								core.Text{
									ContentFunc: func() string { return tItem().Content },
									Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
							},
						}
					}),
			},
		}

	case protocol.TimelineError:
		message := []core.Node{
			core.Text{
				ContentFunc: func() string { return TimelineErrorText(cx, app, itemFn().Item) },
				Style:       core.Style{FontSize: 12.5},
				StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
			},
		}
		// Error rows never change once appended, so the optional detail line is decided when the row is built.
		if TimelineErrorDetail(cx, itemFn().Item) != "" {
			message = append(message, core.Text{
				ContentFunc: func() string { return TimelineErrorDetail(cx, itemFn().Item) },
				Style:       core.Style{FontSize: 11.5},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			})
		}
		wayOut := failedTurnAction(app, sessionID, row)
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: theme.StatusDanger(cx.Dark())}
			},
			Children: []core.Node{
				theme.Icon(lucide.CircleAlert, 15, func() core.Color { return theme.StatusDanger(cx.Dark()) }),
				core.View{
					Style:    core.Style{Direction: core.Column, Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: message,
				},
				wayOut,
			},
		}

	case protocol.TimelinePlugin:
		return pluginTimelineCard(cx, itemFn)

	case protocol.TimelineUsageResumed:
		return usageLimitResumedRow(cx, func() protocol.TimelineItem { return itemFn().Item })

	case protocol.TimelineCompaction:
		return compactionCard(cx, app, sessionID, itemFn)

	case protocol.TimelineGoalTurn:
		return goalTurnRow(cx, itemFn)

	case protocol.TimelineGoalAchieved:
		return goalAchievedDivider(cx, itemFn)

	case protocol.TimelineVisual:
		return visualTimelineCard(cx, app, itemFn)

	case protocol.TimelineAutoReview:
		return autoReviewRow(cx, itemFn)

	case protocol.TimelinePromptCanceled:
		return promptCanceledRow(cx, itemFn)

	case protocol.TimelineRestack:
		return restackTimelineCard(cx, app, itemFn)

	case protocol.TimelineTurnInterrupted:
		return TurnInterruptedRow(cx, itemFn)

	case protocol.TimelineQuestion:
		return askedQuestionRow(cx, itemFn)

	default:
		return core.View{
			Style: core.Style{Padding: core.Symmetric(4, 8), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return itemFn().Item.Text },
					Style:       core.Style{FontSize: 11.5},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				},
			},
		}
	}
}

// hasToolOutput reports whether reviewdata.ToolOutput(d) would return a non-empty string without allocating or joining output buffers.
func hasToolOutput(d *protocol.ToolCallDetail) bool {
	if d == nil {
		return false
	}
	return d.Command != "" || d.OldString != "" || d.NewString != "" || d.Output != "" || d.ExitCode != nil || d.Content != "" || len(d.RawInput) > 0
}

var fileLinkPathByteTable = [256]bool{
	'-': true, '.': true, '/': true, '_': true,
	'0': true, '1': true, '2': true, '3': true, '4': true, '5': true, '6': true, '7': true, '8': true, '9': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true, 'I': true, 'J': true,
	'K': true, 'L': true, 'M': true, 'N': true, 'O': true, 'P': true, 'Q': true, 'R': true, 'S': true, 'T': true,
	'U': true, 'V': true, 'W': true, 'X': true, 'Y': true, 'Z': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true, 'i': true, 'j': true,
	'k': true, 'l': true, 'm': true, 'n': true, 'o': true, 'p': true, 'q': true, 'r': true, 's': true, 't': true,
	'u': true, 'v': true, 'w': true, 'x': true, 'y': true, 'z': true,
}

func isFileLinkPathByte(b byte) bool { return fileLinkPathByteTable[b] }

// isFileLinkName reports whether file has the ending of source code or of a file that Kaji shows in another way.
func isFileLinkName(file string) bool {
	ext := path.Ext(file)
	if ext == "" {
		return false
	}
	switch strings.ToLower(ext[1:]) {
	case "go", "ts", "tsx", "js", "jsx", "py", "rs", "md", "yaml", "yml", "json", "toml", "sh", "css", "html", "sql",
		"c", "h", "cc", "cpp", "hpp", "cs", "m", "mm", "swift", "kt", "kts", "java", "rb", "php", "lua", "dart", "vue", "svelte", "scss", "proto", "xml", "txt",
		"mjs", "cjs", "mts", "cts", "jsonc", "astro", "graphql", "prisma", "tf", "ps1", "zig", "scala", "ipynb", "ets":
		return true
	}
	return state.IsImagePath(file) || state.PreviewKind(file, "") != "" || state.MediaKind(file) != "" || office.KindOf(file) != ""
}

// isFileLinkPath reports whether p is written as a path. Names of all languages count, and folders as web frameworks name them: "@types", "[id]", "(group)", "+page". Spaces do not, as nothing tells such a name from a command. paired says that p is certain to be code: without it only plain ASCII names count, since text between two pieces of code may have no spaces either.
func isFileLinkPath(p string, paired bool) bool {
	start := true // of a file or folder
	for i := 0; i < len(p); {
		b := p[i]
		if isFileLinkPathByte(b) {
			start = b == '/'
			i++
			continue
		}
		if !paired {
			return false
		}
		if b < utf8.RuneSelf {
			switch b {
			case '@', '+', '(':
				if !start {
					return false
				}
			case '[':
				if !start && p[i-1] != '[' {
					return false
				}
			case ')', ']':
			default:
				return false
			}
			start = false
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(p[i:])
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r) {
			return false
		}
		start = false
		i += n
	}
	return true
}

func isValidFileLinkToken(tok string, paired bool) bool {
	if len(tok) < 4 {
		return false
	}
	file := tok
	// Skip scanning for a line/range suffix if the trailing byte is not a digit.
	if last := tok[len(tok)-1]; last >= '0' && last <= '9' {
		file, _ = chatview.SplitPlace(tok)
	}
	return strings.LastIndexByte(file, '.') > 0 && isFileLinkName(file) && isFileLinkPath(file, paired)
}

// FileLinkIcon is the icon of a file that a reply names.
func FileLinkIcon(tok string) func() *core.SVG {
	file, _ := chatview.SplitPlace(tok)
	switch {
	case state.IsImagePath(file):
		return lucide.Image
	case state.MediaKind(file) != "" || state.PreviewKind(file, "") != "" || office.KindOf(file) != "":
		return lucide.FileText
	}
	return lucide.FileCode
}

// ExtractFileLinkTokens returns the files that text names as code, at most eight and each once.
func ExtractFileLinkTokens(text string) []string {
	if len(text) < 6 {
		return nil
	}
	pos := strings.IndexByte(text, '`')
	if pos < 0 {
		return nil
	}
	var buf [8]string
	n := 0
	rawMatches := 0
	// The first backtick opens a piece of code and the next one closes it, unless one has no partner.
	paired := true
	for pos < len(text) && rawMatches < 8 {
		next := strings.IndexByte(text[pos+1:], '`')
		if next < 0 {
			break
		}
		closeIdx := pos + 1 + next
		tok := text[pos+1 : closeIdx]
		if isValidFileLinkToken(tok, paired) {
			rawMatches++
			if !slices.Contains(buf[:n], tok) {
				buf[n] = tok
				n++
			}
			// Resume search after the closing backtick (matching FindAllStringSubmatch non-overlapping consumption).
			rem := strings.IndexByte(text[closeIdx+1:], '`')
			if rem < 0 {
				break
			}
			pos = closeIdx + 1 + rem
			continue
		}
		// Closing backtick could be the opening backtick of the next span.
		pos = closeIdx
		paired = !paired
	}
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	copy(out, buf[:n])
	return out
}
