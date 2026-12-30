package screens

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotModel names what b answers with: its coding agent, and the model when the bot does not use the agent's own choice (tracked).
func BotModel(app *state.AppState, b protocol.Bot) string {
	name := b.Provider
	if p := app.ProviderByID(b.Provider); p != nil && p.Label != "" {
		name = p.Label
	}
	if name == "" || b.Model == "" {
		return cmp.Or(name, b.Model)
	}
	return name + " · " + b.Model
}

func LocalizedConnectorHint(cx *core.Scope, c protocol.BotConnector, handle string) string {
	if c.Kind == protocol.BotConnectorPlugin {
		return locales.BotsPluginHint(cx, cmp.Or(c.AccountLabel, c.AppID))
	}
	if c.Kind.ChatService() {
		if c.AccountLabel == "" {
			return locales.BotsChatConnecting(cx, ConnectorName(c.Kind))
		}
		return locales.BotsChatHint(cx, c.AccountLabel, ConnectorName(c.Kind))
	}
	lang := strings.ToLower(i18n.Language(cx))
	target := strings.TrimSpace(c.ChannelOrRepo)
	h := "@" + strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if strings.HasPrefix(lang, "zh") {
		switch c.Kind {
		case protocol.BotConnectorSlack:
			if target != "" {
				return fmt.Sprintf("在 %s 提及 %s 或直接私信 %s", target, h, h)
			}
			return fmt.Sprintf("在已连接频道提及 %s 或直接私信 %s", h, h)
		case protocol.BotConnectorGitHub:
			if target != "" {
				return fmt.Sprintf("在 %s 的 Issue / PR 中提及 @kaji %s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("在 Issue 或 Pull Request 中提及 @kaji %s", strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorLinear:
			if target != "" {
				return fmt.Sprintf("在团队 %s 的议题中提及 @Kaji 或打标签 bot:%s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("在议题中提及 @Kaji %s 或打标签 bot:%s", strings.TrimPrefix(h, "@"), strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorGoogle:
			return "Google 的内容不会自动传给机器人"
		case protocol.BotConnectorWebhook:
			return "使用 X-Kaji-Signature-256 签名向 Webhook URL 发送 JSON"
		case protocol.BotConnectorMCP:
			if target != "" {
				return fmt.Sprintf("已挂载 MCP 服务器 %s", target)
			}
			return "已为该机器人挂载 MCP 工具"
		}
	} else if strings.HasPrefix(lang, "ja") {
		switch c.Kind {
		case protocol.BotConnectorSlack:
			if target != "" {
				return fmt.Sprintf("%s で %s をメンション、または %s に DM", target, h, h)
			}
			return fmt.Sprintf("接続チャンネルで %s をメンション、または DM", h)
		case protocol.BotConnectorGitHub:
			if target != "" {
				return fmt.Sprintf("%s の Issue / PR で @kaji %s をメンション", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("Issue や Pull Request で @kaji %s をメンション", strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorLinear:
			if target != "" {
				return fmt.Sprintf("チーム %s の Issue で @Kaji をメンション、またはラベル bot:%s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("Issue で @Kaji %s をメンション、またはラベル bot:%s", strings.TrimPrefix(h, "@"), strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorGoogle:
			return "Google の内容がボットに自動で届くことはありません"
		case protocol.BotConnectorWebhook:
			return "X-Kaji-Signature-256 署名付きで Webhook URL に JSON を POST"
		case protocol.BotConnectorMCP:
			if target != "" {
				return fmt.Sprintf("MCP サーバー %s を接続中", target)
			}
			return "MCP ツールをこのボットに接続済み"
		}
	}
	if strings.TrimSpace(c.HowToAsk) != "" {
		return c.HowToAsk
	}
	return protocol.FormatBotHowToAsk(c.Kind, handle, target)
}

func StripBotInternalContext(text string) string {
	s := strings.TrimSpace(text)
	// Bots created before the system prompt moved out of the first turn sent it in the message, ending with the owner's request under "## Request".
	if strings.HasPrefix(s, "[Kaji Bot Context:") {
		if idx := strings.LastIndex(s, "\n## Request\n"); idx >= 0 {
			s = strings.TrimSpace(s[idx+len("\n## Request\n"):])
		}
	}
	// The daemon puts these blocks before the owner's words, any of them. The excerpt is one quoted line.
	for range 3 {
		for _, tag := range [][2]string{{"[Current MEMORY.md excerpt", "\n\n"}, {"[Primary Bot Live Directory]", "[/Primary Bot Live Directory]"}, {"[Kaji work records:", "\n[/Kaji work records]"}} {
			if !strings.HasPrefix(s, tag[0]) {
				continue
			}
			if idx := strings.Index(s, tag[1]); idx >= 0 {
				s = strings.TrimSpace(s[idx+len(tag[1]):])
			}
		}
	}
	return s
}

func BotSessionStatusLabel(cx *core.Scope, st protocol.SessionStatus) string {
	switch st {
	case protocol.SessionStatusInitializing:
		return locales.SessionStatusInitializing(cx)
	case protocol.SessionStatusRunning:
		return locales.SessionStatusRunning(cx)
	case protocol.SessionStatusIdle:
		return locales.SessionStatusIdle(cx)
	case protocol.SessionStatusError:
		return locales.SessionStatusError(cx)
	case protocol.SessionStatusClosed:
		return locales.SessionStatusClosed(cx)
	default:
		return string(st)
	}
}

func BotDeleteDialog(cx *core.Scope, app *state.AppState, confirmDeleteID *core.Signal[string]) core.Node {
	return motion.AlertDialog{
		TestID: "bot-delete-dialog",
		Open:   func() bool { return confirmDeleteID.Get() != "" },
		TitleFunc: func() string {
			name := ""
			for _, b := range app.Bots.Bots.Get() {
				if b.ID == confirmDeleteID.Get() {
					name = b.Name
				}
			}
			return locales.BotsDeleteTitle(cx, name)
		},
		DescriptionFunc: func() string { return locales.BotsDeleteBotDetail(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				confirmDeleteID.Set("")
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirmDeleteID.Set("") }},
			{
				TestID:   "bot-delete-confirm",
				TextFunc: func() string { return locales.ActionDelete(cx) },
				Role:     core.AlertDestructive,
				OnPress: func() {
					id := confirmDeleteID.GetUntracked()
					confirmDeleteID.Set("")
					app.Bots.DeleteBot(id, false)
				},
			},
		},
	}
}

// BotMessagesShown is how much of a bot's conversation its page shows.
const BotMessagesShown = 30

// PerSelection builds a page or panel anew for each bot, group or board that id names, so what was typed for one is not sent to or saved for the next.
func PerSelection(id func() string, build func(*core.Scope) core.Node) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		id()
		return core.Untracked(cx, func() core.Node { return build(cx) })
	})
}

// BotChatDraft is the message being written to the bot or group id, which is there again when its page is, also after the app was closed.
func BotChatDraft(cx *core.Scope, app *state.AppState, id string) *core.Signal[string] {
	draft := core.NewSignal(cx, "")
	app.Chat.KeepDraft(cx, func() string { return "bot:" + id }, draft)
	return draft
}

// BotWorkerDraft is the task being written for a new worker of the open bot. Each bot keeps its own.
func BotWorkerDraft(cx *core.Scope, app *state.AppState) *core.Signal[string] {
	draft := core.NewSignal(cx, "")
	app.Chat.KeepDraft(cx, func() string {
		if id := app.Bots.SelectedBotID.Get(); id != "" {
			return "worker:" + id
		}
		return ""
	}, draft)
	return draft
}

func LastOf[T any](list []T, n int) []T { return list[max(0, len(list)-n):] }

func filterBotRows(rows []protocol.TimelineRow, includeMessages, includeTools bool) []protocol.TimelineRow {
	if len(rows) == 0 {
		return nil
	}
	n := 0
	for i := range rows {
		r := &rows[i]
		if r.Retired || r.Item.GoOn {
			continue
		}
		switch r.Item.Type {
		case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineError, protocol.TimelineTurnInterrupted:
			if includeMessages && strings.TrimSpace(r.Item.Text) != "" {
				n++
			}
		case protocol.TimelineToolCall:
			if includeTools && strings.TrimSpace(r.Item.ToolName) != "" {
				n++
			}
		}
	}
	if n == 0 {
		return nil
	}
	msgs := make([]protocol.TimelineRow, 0, n)
	for i := range rows {
		r := &rows[i]
		if r.Retired || r.Item.GoOn {
			continue
		}
		switch r.Item.Type {
		case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineError, protocol.TimelineTurnInterrupted:
			if includeMessages && strings.TrimSpace(r.Item.Text) != "" {
				msgs = append(msgs, *r)
			}
		case protocol.TimelineToolCall:
			if includeTools && strings.TrimSpace(r.Item.ToolName) != "" {
				msgs = append(msgs, *r)
			}
		}
	}
	return msgs
}

// BotRows is the whole bot conversation, including messages and tool activity.
func BotRows(app *state.AppState, b protocol.Bot) []protocol.TimelineRow {
	if b.HomeSessionID == "" {
		return nil
	}
	return filterBotRows(app.TimelineSignal(b.HomeSessionID).Get(), true, true)
}

// BotMessageRows is the conversational part of a bot's timeline. Tool calls
// belong to the Activity tab and stay out of the message stream.
func BotMessageRows(app *state.AppState, b protocol.Bot) []protocol.TimelineRow {
	if b.HomeSessionID == "" {
		return nil
	}
	return filterBotRows(app.TimelineSignal(b.HomeSessionID).Get(), true, false)
}

// botPagesWithoutMessage is how many older pages in a row FillBotMessages reads that hold only work.
const botPagesWithoutMessage = 20

// FillBotMessages reads older pages of bot's conversation while shown and its messages are fewer than the page shows, as the newest page can hold nothing but work. It ends at the start of the conversation, and after botPagesWithoutMessage pages without a message. A page that could not be read is asked for again only over another connection.
func FillBotMessages(cx *core.Scope, app *state.AppState, bot func() protocol.Bot, shown func() bool) {
	type page struct {
		session string
		conn    uint64
		first   int64
	}
	var asked page
	var had, empty int
	cx.Effect(func() {
		b := bot()
		if b.HomeSessionID == "" || !shown() || !app.Connected() {
			return
		}
		view := app.TimelineView(b.HomeSessionID)
		rows := app.TimelineSignal(b.HomeSessionID).Get()
		if !view.Loaded.Get() || !view.HasOlder.Get() || view.LoadingOlder.Get() || len(rows) == 0 {
			return
		}
		next := page{b.HomeSessionID, app.ConnGen.Get(), rows[0].Sequence}
		if next.session != asked.session {
			had, empty = 0, 0
		}
		n := len(BotMessageRows(app, b))
		if n >= BotMessagesShown || next == asked {
			return
		}
		if n > had {
			empty = 0
		}
		if empty == botPagesWithoutMessage {
			return
		}
		asked, had = next, n
		empty++
		cx.Untrack(func() { app.LoadOlderTimeline(b.HomeSessionID) })
	})
}

// BotActivityRows is the work the bot did between messages.
func BotActivityRows(app *state.AppState, b protocol.Bot) []protocol.TimelineRow {
	if b.HomeSessionID == "" {
		return nil
	}
	return filterBotRows(app.TimelineSignal(b.HomeSessionID).Get(), false, true)
}

// TakeDraft empties the fields of a form that has been sent. The function it returns puts their text back, unless the form has been used since.
func TakeDraft(fields ...*core.Signal[string]) (putBack func()) {
	texts := make([]string, len(fields))
	for i, f := range fields {
		texts[i] = f.GetUntracked()
		f.Set("")
	}
	return func() {
		if slices.ContainsFunc(fields, func(f *core.Signal[string]) bool { return f.GetUntracked() != "" }) {
			return
		}
		for i, f := range fields {
			f.Set(texts[i])
		}
	}
}

// BotMemoryDrafts are the edits of the soul and memory saved holds, nil until they have been read.
func BotMemoryDrafts(cx *core.Scope, saved func() *protocol.BotMemorySnapshot) (soulDraft, memDraft *core.Signal[string]) {
	soulDraft, memDraft = core.NewSignal(cx, ""), core.NewSignal(cx, "")
	// A snapshot replaces a draft only while it holds what was last loaded for the same bot, so one that lands after the user started typing (a slow first load, or a reload after an upkeep or a save of the other draft) does not throw the edit away.
	var loadedBot, loadedSoul, loadedMem string
	follow := func(draft *core.Signal[string], loaded *string, next string, sameBot bool) {
		if cur := draft.GetUntracked(); !sameBot || cur == *loaded || cur == next {
			draft.Set(next)
			*loaded = next
		}
	}
	cx.Effect(func() {
		if snap := saved(); snap != nil {
			cx.Untrack(func() {
				sameBot := snap.BotID == loadedBot
				loadedBot = snap.BotID
				follow(soulDraft, &loadedSoul, snap.Soul, sameBot)
				follow(memDraft, &loadedMem, snap.Memory, sameBot)
			})
		}
	})
	return soulDraft, memDraft
}

// BotProfileSection is the open bot's settings: its name and purpose, session and model, permissions, Look Around and memory upkeep.
func BotProfileSection(cx *core.Scope, app *state.AppState) core.Node {
	nameDraft := core.NewSignal(cx, "")
	purposeDraft := core.NewSignal(cx, "")

	// Reset the drafts only when another bot is selected: tracking the whole bot list would wipe an unsaved edit whenever any bot changes (a pause, a Look Around run, a needs-you count).
	cx.Effect(func() {
		app.Bots.SelectedBotID.Get()
		cx.Untrack(func() {
			if b := app.Bots.SelectedBot(); b != nil {
				nameDraft.Set(b.Name)
				purposeDraft.Set(b.Purpose)
			}
		})
	})

	saveProfile := func() {
		b := app.Bots.SelectedBot()
		name := strings.TrimSpace(nameDraft.GetUntracked())
		if b == nil || name == "" {
			return
		}
		purpose := strings.TrimSpace(purposeDraft.GetUntracked())
		app.Bots.UpdateBot(protocol.BotUpdateRequest{
			BotID:   b.ID,
			Name:    &name,
			Purpose: &purpose,
		})
	}

	return motion.FormSection{
		TitleFunc: func() string { return locales.BotsProfileTitle(cx) },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 14)},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-edit-name",
								Value:           nameDraft.Get,
								OnChange:        nameDraft.Set,
								OnSubmit:        func(string) { saveProfile() },
								PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
								LabelFunc:       func() string { return locales.BotsFieldName(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 2, MinWidth: core.Pt(200)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-edit-purpose",
								Value:           purposeDraft.Get,
								OnChange:        purposeDraft.Set,
								OnSubmit:        func(string) { saveProfile() },
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
								LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					motion.Action{
						TestID:   "bot-edit-profile-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  saveProfile,
					},
				},
			},
			motion.FormRow{
				TitleFunc:  func() string { return locales.BotsPrimarySwitchLabel(cx) },
				DetailFunc: func() string { return locales.BotsPrimarySwitchDetail(cx) },
				Control: motion.Switch{
					TestID: "bot-primary-switch",
					Checked: func() bool {
						b := app.Bots.SelectedBot()
						return b != nil && b.IsPrimary
					},
					OnChange: func(on bool) {
						b := app.Bots.SelectedBot()
						if b == nil {
							return
						}
						if on {
							app.Bots.SetPrimaryBot(b.ID)
						} else if b.IsPrimary {
							app.Bots.SetPrimaryBot("")
						}
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.ComposerProvider(cx) },
				Control: motion.Select[string]{
					TestID: "bot-provider-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil {
							return b.Provider
						}
						return ""
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil && v != "" && v != b.Provider {
							empty := ""
							app.Bots.UpdateBot(protocol.BotUpdateRequest{
								BotID:    b.ID,
								Provider: &v,
								Model:    &empty,
							})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						var opts []ui.Option[string]
						seen := map[string]bool{}
						for _, p := range app.Providers.Get() {
							if !p.Enabled {
								continue
							}
							lbl := p.Label
							if lbl == "" {
								lbl = p.Provider
							}
							opts = append(opts, ui.Option[string]{Value: p.Provider, Label: lbl})
							seen[p.Provider] = true
						}
						if b := app.Bots.SelectedBot(); b != nil && b.Provider != "" && !seen[b.Provider] {
							opts = append(opts, ui.Option[string]{Value: b.Provider, Label: b.Provider})
						}
						return opts
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.ComposerModel(cx) },
				Control: motion.Select[string]{
					TestID:     "bot-model-select",
					Searchable: true,
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil {
							return b.Model
						}
						return ""
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil && v != b.Model {
							app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Model: &v})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						opts := []ui.Option[string]{{Value: "", Label: locales.SavedPromptFieldDefault(cx)}}
						b := app.Bots.SelectedBot()
						if b == nil {
							return opts
						}
						seen := map[string]bool{"": true}
						if p := app.ProviderByID(b.Provider); p != nil {
							for _, m := range p.Models {
								if seen[m.ID] {
									continue
								}
								lbl := m.Label
								if lbl == "" {
									lbl = m.ID
								}
								opts = append(opts, ui.Option[string]{Value: m.ID, Label: lbl})
								seen[m.ID] = true
							}
						}
						if b.Model != "" && !seen[b.Model] {
							opts = append(opts, ui.Option[string]{Value: b.Model, Label: b.Model})
						}
						return opts
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsPermissionMode(cx) },
				Control: motion.Select[string]{
					TestID: "bot-permission-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil {
							return string(b.PermissionMode)
						}
						return string(protocol.BotPermAsk)
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil {
							pm := protocol.BotPermissionMode(v)
							app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, PermissionMode: &pm})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
							{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
							{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
							{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
						}
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsLookAroundInterval(cx) },
				Control: motion.Select[string]{
					TestID: "bot-lookaround-select",
					Value: func() string {
						b := app.Bots.SelectedBot()
						if b == nil || !b.LookAroundEnabled || b.LookAroundHours <= 0 {
							return "0"
						}
						return strconv.Itoa(b.LookAroundHours)
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil {
							hrs, _ := strconv.Atoi(v)
							enabled := hrs > 0
							app.Bots.UpdateBot(protocol.BotUpdateRequest{
								BotID:             b.ID,
								LookAroundEnabled: &enabled,
								LookAroundHours:   &hrs,
							})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						current := 0
						if b := app.Bots.SelectedBot(); b != nil && b.LookAroundEnabled {
							current = max(0, b.LookAroundHours)
						}
						return lookAroundOptions(cx, "0", current)
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsMemoryUpkeepLabel(cx) },
				Control: motion.Select[string]{
					TestID: "bot-upkeep-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil && b.MemoryUpkeep != "" {
							return string(b.MemoryUpkeep)
						}
						return string(protocol.BotMemoryUpkeepDaily)
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil {
							freq := protocol.BotMemoryUpkeepFrequency(v)
							app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, MemoryUpkeep: &freq})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: string(protocol.BotMemoryUpkeepDaily), Label: locales.BotsUpkeepDaily(cx)},
							{Value: string(protocol.BotMemoryUpkeepWeekly), Label: locales.BotsUpkeepWeekly(cx)},
							{Value: string(protocol.BotMemoryUpkeepOff), Label: locales.BotsUpkeepOff(cx)},
						}
					},
				},
			},
		},
	}
}
