package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// quickAnswer is the quick task panel once a task was sent: what was asked, the answer as it comes, and a composer for the next question. The steps of the work, its questions and its approvals are in Kaji, where open leads. ref is the composer.
func quickAnswer(cx *core.Scope, app *state.AppState, ref *core.Ref, open func(then func()), newTask func()) core.Node {
	h, colors := app.Home, ui.ColorsOf(cx)
	conversation := chat.NewConversationState(cx)
	draft := core.NewSignal(cx, "")
	id := core.NewMemo(cx, func() string { return h.QuickAnswer().SessionID }).Get
	session := func() *protocol.SessionSnapshot { return app.Session(id()) }
	all := func() []protocol.TimelineRow {
		if id() == "" {
			return nil
		}
		return app.TimelineSignal(id()).Get()
	}
	rows := core.NewMemoFunc(cx, func() []protocol.TimelineRow { return state.QuickAnswerRows(all()) }, nil)
	waiting := core.NewMemo(cx, func() bool {
		a := session()
		return a != nil && len(a.PendingQuestions)+len(a.PendingPermissions) > 0
	}).Get
	running := core.NewMemo(cx, func() bool {
		a := session()
		return a == nil || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing
	}).Get
	title := func() string {
		if a := session(); a != nil && a.Title != "" {
			return a.Title
		}
		return locales.QuickTask(cx)
	}
	step := func() string {
		if s := state.QuickAnswerStep(all()); s != nil {
			return strings.TrimSpace(protocol.ToolLabel(s.ToolName) + " " + reviewdata.ToolSummary(s.Detail))
		}
		return locales.SessionStatusRunning(cx)
	}
	send := func() {
		text, to := draft.GetUntracked(), core.Untracked(cx, id)
		if to == "" {
			return
		}
		draft.Set("")
		app.SendQuickFollowUp(to, text, func(text string) {
			if strings.TrimSpace(draft.GetUntracked()) == "" {
				draft.Set(text)
			}
		})
	}
	return core.Group{
		core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(44), Padding: core.Edges{Left: 16, Right: 10}, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children: []core.Node{
				core.Text{
					ContentFunc: title, MaxLines: 1,
					Style:     core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
				},
				motion.Action{TestID: "quick-answer-open", TextFunc: func() string { return locales.QuickTaskOpenInKaji(cx) }, Icon: lucide.AppWindow, Variant: ui.ButtonOutline, Size: ui.SizeSmall, Disabled: func() bool { return id() == "" }, OnPress: func() { open(nil) }},
				motion.IconButton{TestID: "quick-answer-new", Icon: lucide.Plus, Size: 26, LabelFunc: func() string { return locales.QuickTaskNew(cx) }, OnPress: newTask},
			},
		},
		core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
			chat.Conversation{TestID: "quick-answer-conversation", State: conversation, ContentWidth: 640, JumpLabel: locales.ChatJumpToLatest(cx), Children: []core.Node{
				core.View{Style: core.Style{Gap: 12, Padding: core.All(16)}, Children: []core.Node{
					// The question shows before the session has it.
					core.Show{When: func() bool { return len(rows.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
						return quickQuestion(func() string { return h.QuickAnswer().Text })
					}},
					core.EachFunc(rows.Get, func(r protocol.TimelineRow) int64 { return r.Sequence }, reviewdata.EqualTimelineRow,
						func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
							return quickAnswerRow(cx, app, item, open)
						}),
					core.Show{When: func() bool { return running() && !waiting() }, Then: func(cx *core.Scope) core.Node {
						return core.View{TestID: "quick-answer-running", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
							ui.Spinner{Size: 12},
							core.Text{ContentFunc: step, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
						}}
					}},
				}},
			}},
		}},
		core.Show{When: waiting, Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "quick-answer-waiting",
				Style:  core.Style{Padding: core.Symmetric(8, 16), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{theme.Textf(func() string { return locales.QuickTaskWaiting(cx) }, 12, ui.Medium, colors.Text)},
			}
		}},
		core.View{Style: core.Style{Padding: core.Edges{Top: 6, Right: 12, Bottom: 12, Left: 12}, FlexShrink: core.NoShrink}, Children: []core.Node{
			chat.Composer{
				TestID: "quick-answer-composer", Ref: ref, AutoFocus: true, State: conversation,
				Draft: draft.Get, OnDraftChange: draft.Set, ContinueLists: true, SubmitBehaviorFunc: workspace.ReturnKey(cx, app),
				LabelFunc:       func() string { return locales.QuickTaskFollowUp(cx) },
				PlaceholderFunc: func() string { return locales.QuickTaskFollowUp(cx) },
				SendLabelFunc:   func() string { return locales.SessionSend(cx) },
				StopLabelFunc:   func() string { return locales.SessionStop(cx) },
				Running:         func() bool { return id() != "" && running() },
				OnSend:          send,
				OnStop:          func() { app.StopSideChat(core.Untracked(cx, id)) },
			},
		}},
	}
}

// quickQuestion is one question of the user.
func quickQuestion(text func() string) core.Node {
	return chat.Message{Outgoing: true, Children: []core.Node{chat.Bubble{Children: []core.Node{ui.TextView{
		DocumentFunc: func() textview.Document { return workspace.PlainDocument(text()) }, Selectable: true,
		Styles: textview.Styles{textview.PartParagraph: core.Style{FontSize: 13.5}},
	}}}}}
}

// quickAnswerRow is one row of the conversation. A link to a page opens in the system's browser; what only Kaji can show goes there.
func quickAnswerRow(cx *core.Scope, app *state.AppState, item func() protocol.TimelineRow, open func(then func())) core.Node {
	switch item().Item.Type {
	case protocol.TimelineUserMessage:
		return quickQuestion(func() string { return state.SentText(item()) })
	case protocol.TimelineAssistantMessage:
		id := item().SessionID
		return reading.Text(cx, app, ui.TextView{
			TestID: "quick-answer-text", MarkdownFunc: func() string { return item().Item.Text }, Selectable: true,
			Options: textview.Options{Streaming: item().Item.Streaming},
			OnLinkPress: func(e textview.LinkPressEvent) {
				l := core.Untracked(cx, func() chatview.Link { return reviewdata.ReplyLink(app, id, e.URL) })
				if l.Kind == chatview.LinkExternal && !app.ServedElsewhere(l.URL) && !app.ReturnsToComputer(l.URL) {
					app.OpenWebLink(l.URL)
					return
				}
				open(func() { reviewdata.OpenReplyLink(app, id, e.URL) })
			},
			RenderImage:  func(cx *core.Scope, img textview.Image) core.Node { return reviewdata.ReplyImage(cx, app, id, img) },
			Extensions:   []textview.Extension{reviewdata.RedactedExtension},
			RenderCustom: reviewdata.RedactedChip,
		})
	}
	return workspace.SubagentTimelineRow(cx, app, item)
}
