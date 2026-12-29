package thread

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// threadSheet is a sheet or a dialog about one message. The message stays while it closes, so its content does not vanish before it.
type threadSheet struct {
	open *core.Signal[bool]
	row  *core.Signal[protocol.TimelineRow]
}

func newThreadSheet(cx *core.Scope) threadSheet {
	return threadSheet{open: core.NewSignal(cx, false), row: core.NewSignalFunc(cx, protocol.TimelineRow{}, nil)}
}

func (s threadSheet) show(row protocol.TimelineRow) { s.row.Set(row); s.open.Set(true) }
func (s threadSheet) close()                        { s.open.Set(false) }

var fileActionTestIDs = [...]string{
	"message-file-0", "message-file-1", "message-file-2", "message-file-3",
	"message-file-4", "message-file-5", "message-file-6", "message-file-7",
}

type a11yActionsKey struct {
	lang         string
	itemType     protocol.TimelineItemType
	streaming    bool
	hasDetails   bool
	canTranslate bool
	speakStop    bool
}

type a11yActionsCache struct {
	valid bool
	key   a11yActionsKey
	out   []core.AccessibilityAction
}

// accessibilityActions builds the assistive-technology action list for row
// directly without allocating action-sheet closures, copy text, or readable
// markdown unless a translation label actually requires it.
func (t *phoneThread) accessibilityActions(cx *core.Scope, row protocol.TimelineRow, cache *a11yActionsCache) []core.AccessibilityAction {
	app, item := t.App, row.Item
	lang := i18n.Language(cx)
	if item.Type == protocol.TimelineUserMessage {
		k := a11yActionsKey{lang: lang, itemType: item.Type}
		if cache != nil && cache.valid && cache.key == k {
			return cache.out
		}
		out := []core.AccessibilityAction{
			{Name: "message-copy", Label: locales.ActionCopy(cx)},
			{Name: "message-select", Label: locales.PhThreadSelectText(cx)},
			{Name: "message-share", Label: locales.PictureShare(cx)},
			{Name: "message-edit", Label: locales.MessageEdit(cx)},
			{Name: "message-resend", Label: locales.MessageResend(cx)},
			{Name: "message-copy-prompt-link", Label: locales.ComposerCopyPromptLink(cx)},
		}
		if cache != nil {
			cache.valid, cache.key, cache.out = true, k, out
		}
		return out
	}

	id := core.Untracked(cx, t.SessionID)
	canTranslate := app.Translations.Available() && !item.Streaming
	translationsEmpty := !canTranslate || app.Translations.Empty()
	speakStop := false
	if reading := app.ReadingAloud.GetUntracked(); reading != "" && reading == state.SpokenKey(id, item.ID) {
		speakStop = true
	}
	hasDetails := item.TurnModel != "" || item.TurnDurationMs > 0 || item.TurnUsage != nil
	fileLinks := workspace.ExtractFileLinkTokens(item.Text)
	k := a11yActionsKey{
		lang:         lang,
		itemType:     item.Type,
		streaming:    item.Streaming,
		hasDetails:   hasDetails,
		canTranslate: canTranslate,
		speakStop:    speakStop,
	}
	if cache != nil && cache.valid && len(fileLinks) == 0 && translationsEmpty && cache.key == k {
		return cache.out
	}

	out := make([]core.AccessibilityAction, 0, 11+len(fileLinks))
	out = append(out,
		core.AccessibilityAction{Name: "message-copy", Label: locales.ActionCopy(cx)},
		core.AccessibilityAction{Name: "message-select", Label: locales.PhThreadSelectText(cx)},
		core.AccessibilityAction{Name: "message-share", Label: locales.PictureShare(cx)},
	)
	if !item.Streaming {
		out = append(out,
			core.AccessibilityAction{Name: "message-quote", Label: locales.ComposerQuote(cx)},
			core.AccessibilityAction{Name: "message-side-chat", Label: locales.SideChatAsk(cx)},
		)
	}
	if canTranslate {
		label := locales.TranslateReply(cx)
		if !translationsEmpty {
			label = app.Translations.Label(cx, t.SessionID(), item.ID, readableReply(item.Text))
		}
		out = append(out, core.AccessibilityAction{Name: "message-translate", Label: label})
	}
	speakLabel := locales.ChatReadAloud(cx)
	if speakStop {
		speakLabel = locales.ChatReadAloudStop(cx)
	}
	out = append(out,
		core.AccessibilityAction{Name: "message-speak", Label: speakLabel},
		core.AccessibilityAction{Name: "message-rule", Label: locales.PhThreadSaveRule(cx)},
		core.AccessibilityAction{Name: "message-fork", Label: locales.PhThreadForkHere(cx)},
		core.AccessibilityAction{Name: "message-rewind", Label: locales.PhThreadRewind(cx)},
	)
	if hasDetails {
		out = append(out, core.AccessibilityAction{Name: "message-details", Label: locales.PhThreadDetails(cx)})
	}
	for i, link := range fileLinks {
		var name string
		if i < len(fileActionTestIDs) {
			name = fileActionTestIDs[i]
		} else {
			name = "message-file-" + strconv.Itoa(i)
		}
		out = append(out, core.AccessibilityAction{Name: name, Label: link})
	}
	if cache != nil {
		if len(fileLinks) == 0 && translationsEmpty {
			cache.valid, cache.key, cache.out = true, k, out
		} else {
			cache.valid, cache.out = false, nil
		}
	}
	return out
}

// actions are what a message offers: on a long press, and by name to assistive technology.
func (t *phoneThread) actions(cx *core.Scope, row protocol.TimelineRow) []phone.ActionRow {
	app, item := t.App, row.Item
	id := core.Untracked(cx, t.SessionID)
	action := func(id string, icon phone.Icon, text func(*core.Scope) string, run func()) phone.ActionRow {
		return phone.ActionRow{TestID: id, Icon: icon, Text: func() string { return text(cx) }, OnPress: run}
	}
	// said is the message as it shows: a reply can show its translation.
	said, translation := phoneMessageCopyText(item), workspace.TranslationOf(app, t.SessionID, func() protocol.TimelineRow { return row }, readableReply)
	if item.Type == protocol.TimelineAssistantMessage {
		said = translation.Text()
	}
	rows := []phone.ActionRow{
		action("message-copy", lucide.Copy, locales.ActionCopy, func() {
			cx.SetClipboard(said)
			cx.PlayHaptic(core.HapticLight)
		}),
		action("message-select", lucide.TextCursorInput, locales.PhThreadSelectText, func() { t.selecting.show(row) }),
		action("message-share", lucide.Share, locales.PictureShare, func() { app.ShareText(said) }),
	}
	if item.Type == protocol.TimelineUserMessage {
		return append(rows, action("message-edit", lucide.Pencil, locales.MessageEdit, func() {
			app.Chat.EditMessage(id, row)
			app.Shell.FocusComposer.Set(true)
		}), action("message-resend", lucide.RotateCw, locales.MessageResend, func() {
			app.ResendMessage(state.MessageResend{SessionID: id, Seq: row.Sequence, Text: state.SentText(row), Attachments: item.Attachments})
		}), action("message-copy-prompt-link", lucide.Link, locales.ComposerCopyPromptLink, func() {
			cx.SetClipboard(app.MessagePromptLink(id, item.Text))
			app.NotifyInfo(locales.ComposerPromptLinkCopied(cx))
		}))
	}
	if !item.Streaming {
		rows = append(rows, action("message-quote", lucide.TextQuote, locales.ComposerQuote, func() { t.quote(cx, row) }), action("message-side-chat", lucide.MessageSquarePlus, locales.SideChatAsk, app.AskInSideChat))
	}
	if translation.Offered() {
		rows = append(rows, action("message-translate", lucide.Languages, translation.Label, func() { translation.Toggle(cx) }))
	}
	spoken, speakIcon, speakText := state.SpokenKey(id, item.ID), phone.Icon(lucide.Volume2), locales.ChatReadAloud
	if app.ReadingAloud.GetUntracked() == spoken {
		speakIcon, speakText = lucide.Square, locales.ChatReadAloudStop
	}
	rows = append(rows,
		action("message-speak", speakIcon, speakText, func() { app.ToggleReadAloud(spoken, said) }),
		action("message-rule", lucide.BookOpen, locales.PhThreadSaveRule, func() { t.ruling.show(row) }),
		action("message-fork", lucide.GitFork, locales.PhThreadForkHere, func() { t.forking.show(row) }),
		action("message-rewind", lucide.RotateCcw, locales.PhThreadRewind, func() { t.rewinding.show(row) }),
	)
	if item.TurnModel != "" || item.TurnDurationMs > 0 || item.TurnUsage != nil {
		rows = append(rows, action("message-details", lucide.Info, locales.PhThreadDetails, func() { t.details.show(row) }))
	}
	for i, link := range workspace.ExtractFileLinkTokens(item.Text) {
		rows = append(rows, phone.ActionRow{TestID: "message-file-" + strconv.Itoa(i), Icon: workspace.FileLinkIcon(link), Text: func() string { return link }, CutStart: true, Push: true, OnPress: func() { app.OpenFileLink(link) }})
	}
	return rows
}

// sheets are what the conversation opens over itself.
func (t *phoneThread) sheets(cx *core.Scope) core.Node {
	app := t.App
	cx.Effect(func() {
		if t.rewinding.open.Get() {
			app.Rewind.Load(t.rewinding.row.Get())
		}
	})
	return core.Group{
		phone.Sheet{TestID: "thread-message", Open: t.menu.open.Get, OnClose: t.menu.close, Title: func() string { return locales.PhThreadDetails(cx) }, NoTitle: true, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			var rows []core.Node
			for _, r := range t.actions(cx, t.menu.row.Get()) {
				run := r.OnPress
				r.OnPress = func() { t.menu.close(); run() }
				rows = append(rows, r)
			}
			return phone.Actions(cx, rows...)
		})}},
		t.selectSheet(cx),
		phone.Sheet{TestID: "thread-rewind", Open: t.rewinding.open.Get, OnClose: t.rewinding.close, Title: func() string { return locales.PhThreadRewindAsk(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			mode := func(name string, icon phone.Icon, text func(*core.Scope) string) core.Node {
				return phone.ActionRow{TestID: "thread-rewind-" + name, Icon: icon, Text: func() string { return text(cx) }, Disabled: func() bool { return name != "conversation" && app.Rewind.FilesStay() }, OnPress: func() {
					t.rewinding.close()
					row := t.rewinding.row.GetUntracked()
					app.RewindSessionWithMode(row.SessionID, row.Sequence, name)
				}}
			}
			return core.Group{
				phone.Actions(cx, mode("conversation", lucide.MessagesSquare, locales.RewindModeConversation), mode("files", lucide.Files, locales.RewindModeFiles), mode("both", lucide.RotateCcw, locales.RewindModeBoth)),
				core.Show{When: func() bool { return app.Rewind.Result.Get() != nil }, Then: func(cx *core.Scope) core.Node {
					return phone.Pad(0, workspace.RewindFiles(cx, app, phone.SummarySize(cx)))
				}},
			}
		})}},
		phoneConfirm(cx, "thread-fork", t.forking.open, locales.PhThreadForkAsk, locales.PhThreadForkHere, func() {
			row := t.forking.row.GetUntracked()
			app.ForkSession(row.SessionID, row.Sequence)
		}),
		t.rulingSheet(cx),
		phone.Sheet{TestID: "thread-details", Open: t.details.open.Get, OnClose: t.details.close, Title: func() string { return locales.PhThreadDetails(cx) }, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			it := t.details.row.Get().Item
			var rows []core.Node
			fact := func(id string, label func(*core.Scope) string, value string) {
				rows = append(rows, phone.OrderFact(cx, id, func() string { return label(cx) }, func() string { return value }))
			}
			if it.TurnModel != "" {
				fact("thread-details-model", locales.PhThreadModel, it.TurnModel)
			}
			if it.TurnDurationMs > 0 {
				fact("thread-details-time", locales.PhThreadDuration, phoneSpan(cx, time.Duration(it.TurnDurationMs)*time.Millisecond))
			}
			if it.TurnToolCalls > 0 {
				fact("thread-details-tools", locales.PhThreadToolCalls, strconv.Itoa(it.TurnToolCalls))
			}
			if u := it.TurnUsage; u != nil {
				if u.InputTokens > 0 || u.OutputTokens > 0 {
					fact("thread-details-tokens", locales.PhThreadTokens, locales.PhThreadTokensOf(cx, workspace.CompactCount(int(u.InputTokens)), workspace.CompactCount(int(u.OutputTokens))))
				}
				if cost := workspace.TurnCost(cx, *u); cost != "" {
					fact("thread-details-cost", locales.PhThreadCost, cost)
				}
			}
			if r := it.TurnWork().OutputRate(); r > 0 {
				fact("thread-details-rate", locales.PhThreadRate, protocol.FormatRate(r))
			}
			if all, partial := workspace.SessionSummary(cx, app.Session(t.SessionID())); all != "" {
				if partial {
					all = locales.PhThreadAtLeast(cx, all)
				}
				fact("thread-details-session", locales.PhThreadSessionWork, all)
			}
			return phone.Actions(cx, rows...)
		})}},
		t.stepsSheet(cx),
		t.ownSheet(cx),
		t.besideSheet(cx),
		swarmEndDialog(cx, t.App, t.endingSwarm),
		sideChatSheet(cx, app),
		subagentTranscript(cx, app),
	}
}

func subagentTranscript(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return reviewui.SubagentTranscriptSheet(cx, app)
	}
	return workspace.SubagentTranscriptDialog(cx, app)
}

// selectSheet shows a message as text to select from, which the transcript itself leaves to its long press. A selection of the session's words can be quoted in the next message.
func (t *phoneThread) selectSheet(cx *core.Scope) core.Node {
	app := t.App
	selection := core.NewSignalFunc(cx, core.TextSelection{}, nil)
	selected := func() string { s := selection.Get(); return strings.TrimSpace(cmp.Or(s.Markdown, s.Text)) }
	return phone.Sheet{TestID: "thread-select", Open: t.selecting.open.Get, OnClose: t.selecting.close, Title: func() string { return locales.PhThreadSelectText(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 6, Bottom: 14}, Gap: 14}, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				row := t.selecting.row.Get()
				selection.Set(core.TextSelection{})
				said := func() string { return row.Item.Text }
				if row.Item.Type == protocol.TimelineAssistantMessage {
					said = workspace.TranslationOf(app, t.SessionID, func() protocol.TimelineRow { return row }, readableReply).Text
				}
				return reviewui.PhoneText(cx, app, said, false, true, selection.Set)
			}),
			core.Show{When: func() bool { return t.selecting.row.Get().Item.Type == protocol.TimelineAssistantMessage }, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "quote-selection", Icon: lucide.TextQuote, Text: func() string { return locales.ComposerQuote(cx) }, Disabled: func() bool { return selected() == "" }, OnPress: func() {
					text := core.Untracked(cx, selected)
					t.selecting.close()
					app.AttachResponseQuote(core.Untracked(cx, t.SessionID), t.selecting.row.GetUntracked().Item.ID, text)
					app.Shell.FocusComposer.Set(true)
				}}
			}},
			phone.Button{TestID: "share-selection", Icon: lucide.Share, Text: func() string { return locales.PictureShare(cx) }, Disabled: func() bool { return selected() == "" }, OnPress: func() {
				text := core.Untracked(cx, selected)
				t.selecting.close()
				app.ShareText(text)
			}},
			core.Show{When: func() bool { return t.selecting.row.Get().Item.Type == protocol.TimelineAssistantMessage }, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "ask-selection", Icon: lucide.MessageSquarePlus, Text: func() string { return locales.SideChatAsk(cx) }, Disabled: func() bool { return selected() == "" || !phone.Online(app) }, OnPress: func() {
					text := core.Untracked(cx, selected)
					t.selecting.close()
					app.AskAboutInSideChat(text)
				}}
			}},
			core.Show{When: func() bool {
				return app.Translations.Available() && t.selecting.row.Get().Item.Type == protocol.TimelineAssistantMessage
			}, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "selection-translate", Icon: lucide.Languages, Text: func() string { return locales.TranslateReply(cx) }, Disabled: func() bool { return selected() == "" || !phone.Online(app) }, OnPress: func() {
					text := core.Untracked(cx, selected)
					t.selecting.close()
					app.Translations.TranslatePassage(core.Untracked(cx, t.SessionID), text)
				}}
			}},
			core.Show{When: func() bool {
				return selected() != "" && t.selecting.row.Get().Item.Type == protocol.TimelineAssistantMessage
			}, Then: func(cx *core.Scope) core.Node {
				return core.Each(app.Prompts.OnSelection, func(sp protocol.SavedPrompt) string { return sp.Name }, func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
					name := item().Name
					return phone.Button{TestID: "selection-prompt-" + name, Icon: lucide.Sparkles, Text: func() string { return item().DisplayTitle() }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
						text := core.Untracked(cx, selected)
						t.selecting.close()
						app.Prompts.InsertAbout(name, text)
						app.Shell.FocusComposer.Set(true)
					}}
				})
			}},
		}},
	}}
}

// rulesPage is what a session was told at its start: its rules, its instructions and its MCP servers.
func rulesPage(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	rules := func() []protocol.AppliedRule {
		if a := app.Session(id); a != nil {
			return a.Rules
		}
		return nil
	}
	parts, note := workspace.BriefParts(cx, app, id)
	all := func() []workspace.BriefPart { return slices.Concat(workspace.RuleParts(cx, app, rules()), parts()) }
	return core.View{TestID: "thread-rules", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.TaskRuleBasis(cx) }, phone.Back(cx, app), nil),
		phone.Column("thread-rules-list", phone.Pad(20, core.Each(all, func(p workspace.BriefPart) string { return p.Key }, func(cx *core.Scope, part func() workspace.BriefPart, _ func() int) core.Node {
			return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
				phone.Label(func() string { return part().Title }, phone.TypeMeta, colors.Muted, 2),
				reviewui.PhoneText(cx, app, func() string { return part().Body }, false, true, nil),
			}}
		}), core.Show{When: func() bool { return note() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(note, phone.TypeMeta, colors.Muted, 0)
		}})),
	}}
}
