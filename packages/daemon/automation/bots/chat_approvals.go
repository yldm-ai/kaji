//go:build !js

package bots

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	chatCodeLength = 4
	// chatRequestLimit is the longest command or change that a chat shows. A longer one is decided in Kaji, because nobody may approve what they did not see whole.
	chatRequestLimit = 1500
	// More empty lines or spaces than these push what comes next out of sight.
	chatBlankLines  = 3
	chatBlankSpaces = 40

	chatWaits     = "This waits for an answer in Kaji."
	chatWaitsHint = " To decide such things here, the owner can allow it for a person under Who can ask."
	chatAskGone   = "Nothing waits for this answer anymore."
)

// isPlainToolName matches ^[A-Za-z0-9_ .-]{1,64}$ without regex overhead.
func isPlainToolName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == ' ' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

// feishuFormat matches what Feishu and Lark show formatted in a plain message: a link with other words, a person, and bold, slanted or struck letters.
var feishuFormat = regexp.MustCompile(`\]\(|</?(at|a|b|i|u|s)\b|\*\*`)

func hasFeishuFormat(text string) bool {
	if strings.Contains(text, "](") || strings.Contains(text, "**") {
		return true
	}
	return strings.IndexByte(text, '<') >= 0 && feishuFormat.MatchString(text)
}

var errNotInChat = errors.New("this request cannot be answered in a chat")

// chatAsk is the request of a session that its chat was asked about.
type chatAsk struct {
	conversation string
	// request is the ID of the permission or question.
	request string
	// code names the request in the answer, so that an answer that comes late does not count for the next one.
	code    string
	subject string
	// shown is the text of the permission that the chat was asked about.
	shown string
	// question is nil for a permission.
	question *protocol.SessionQuestionRequest
	// at is the question that code stands for, and answers are those to the ones before.
	at      int
	answers map[string]string
	// unsent is set when the text that asks did not reach the chat.
	unsent bool
}

// askInChat tells the person who asked that the work waits for a decision. When the owner allowed somebody to decide in the chat, it shows there what the decision is about.
func (s *Service) askInChat(sessionID string) {
	// What waits now, which may no longer be what did when this was called.
	a, ok := s.deps.Sessions.Get(sessionID)
	if !ok || len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0 {
		return
	}
	ref, asked := s.chatOfTurn(a)
	connID, to, ok := parseChatRef(ref)
	if !ok {
		return
	}
	s.chats.mu.Lock()
	run := s.chats.runs[connID]
	var who chatapp.Person
	known := false
	if run != nil {
		who, known = run.asked[ref]
	}
	s.chats.mu.Unlock()
	if run == nil || known && !s.mayStillAsk(connID, who) {
		return
	}
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return
	}
	ask, text, err := (*chatAsk)(nil), "", errNotInChat
	deciders := len(s.chatDeciders(conn)) > 0
	if asked && deciders {
		ask, text, err = chatRequest(conn.Kind, a)
	}
	if err != nil {
		s.sayItWaits(run, conn, ref, to, asked && !deciders)
		return
	}
	ask.conversation = chatConversation(connID, to)
	s.chats.mu.Lock()
	if old := s.chats.asks[a.ID]; old != nil && old.request == ask.request {
		if !old.unsent {
			s.chats.mu.Unlock()
			return
		}
		if old.question != nil && old.stillWaits(conn.Kind, a) {
			// The answers to the questions before this one stay.
			again := *old
			again.unsent = false
			ask, text = &again, again.asks(conn.Kind)
		}
	}
	s.chats.asks[a.ID] = ask
	s.chats.mu.Unlock()
	text = s.withoutSecrets(a, text)
	if s.sendChat(run, connID, to, text) != nil {
		s.askUnsent(ask.conversation, text)
	}
}

// askUnsent notes that text did not reach the conversation. When it asks for a decision, which its code tells, nobody there knows of it.
func (s *Service) askUnsent(conversation, text string) {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for id, k := range s.chats.asks {
		if k.conversation == conversation && k.code != "" && strings.Contains(text, k.code) {
			lost := *k
			lost.unsent = true
			s.chats.asks[id] = &lost
		}
	}
}

// sayItWaits tells the chat once per message that Kaji has to decide. A turn can ask for one thing after another, and saying it each time would flood the chat. The store remembers it, because a turn goes on after a restart.
func (s *Service) sayItWaits(run *chatRun, conn protocol.BotConnector, ref string, to chatapp.Address, nobodyDecides bool) {
	claim := "waits:" + ref
	if fresh, err := s.deps.Store.ClaimWebhookDelivery(conn.ID, claim, time.Now(), schedule.WebhookReceiptTTL); err != nil || !fresh {
		return
	}
	text := chatWaits
	// Nobody can be allowed to decide in a chat of a plugin.
	if nobodyDecides && conn.Kind != protocol.BotConnectorPlugin {
		text += chatWaitsHint
	}
	if s.sendChat(run, conn.ID, to, text) != nil {
		_ = s.deps.Store.ReleaseWebhookDelivery(conn.ID, claim)
	}
}

// withoutSecrets masks the saved secrets in what a session sends to a chat. What comes from no session has the zero one.
func (s *Service) withoutSecrets(a protocol.SessionSnapshot, text string) string {
	if s.deps.RedactSession == nil {
		return text
	}
	return s.deps.RedactSession(a, text)
}

// chatOfTurn is the message in a chat that waits for the running turn. asked reports whether the turn began with it. The owner can work in the same session, and what they asked for in Kaji is not for the chat to see or to decide.
func (s *Service) chatOfTurn(a protocol.SessionSnapshot) (ref string, asked bool) {
	due := a.Labels[chatDueLabel]
	rows, err := s.deps.Store.TurnRows(a.ID, a.ActiveTurnID)
	if err != nil {
		return due, false
	}
	i := slices.IndexFunc(rows, func(r protocol.TimelineRow) bool { return r.Item.Type == protocol.TimelineUserMessage })
	if i >= 0 && strings.HasPrefix(rows[i].Item.ID, chatPrefix) {
		return rows[i].Item.ID, true
	}
	return due, false
}

// nextAsk asks the chat about the next request once the one before is decided. It hears every change of a session.
func (s *Service) nextAsk(a protocol.SessionSnapshot) {
	s.chats.mu.Lock()
	ask := s.chats.asks[a.ID]
	if ask == nil || waitsFor(a, ask.request) {
		s.chats.mu.Unlock()
		return
	}
	delete(s.chats.asks, a.ID)
	s.chats.mu.Unlock()
	if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
		go s.askInChat(a.ID)
	}
}

func waitsFor(a protocol.SessionSnapshot, request string) bool {
	return slices.ContainsFunc(a.PendingPermissions, func(p protocol.SessionPermissionRequest) bool { return p.ID == request }) ||
		slices.ContainsFunc(a.PendingQuestions, func(q protocol.SessionQuestionRequest) bool { return q.ID == request })
}

func questionItemsEqual(a, b []protocol.SessionQuestionItem) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		if a[i].Header != b[i].Header ||
			a[i].Question != b[i].Question ||
			a[i].MultiSelect != b[i].MultiSelect ||
			a[i].OptionsOnly != b[i].OptionsOnly ||
			a[i].Secret != b[i].Secret ||
			len(a[i].Options) != len(b[i].Options) ||
			(a[i].Options == nil) != (b[i].Options == nil) {
			return false
		}
		for j := range a[i].Options {
			if a[i].Options[j] != b[i].Options[j] {
				return false
			}
		}
	}
	return true
}

// stillWaits reports whether the session waits for exactly what the chat was asked about. An agent can use the ID of a request again.
func (k *chatAsk) stillWaits(kind protocol.BotConnectorKind, a protocol.SessionSnapshot) bool {
	if k.question != nil {
		return slices.ContainsFunc(a.PendingQuestions, func(q protocol.SessionQuestionRequest) bool {
			return q.ID == k.request && questionItemsEqual(q.Questions, k.question.Questions)
		})
	}
	return slices.ContainsFunc(a.PendingPermissions, func(p protocol.SessionPermissionRequest) bool {
		text, err := permissionText(kind, p)
		return err == nil && p.ID == k.request && text == k.shown
	})
}

func chatConversation(connID string, a chatapp.Address) string {
	return connID + ":" + chatPart.Replace(a.Chat) + ":" + chatPart.Replace(a.Thread)
}

// chatDeciders are the IDs of the people whom the owner allowed to decide in the chats of a connector.
func (s *Service) chatDeciders(conn protocol.BotConnector) []string {
	rules, err := s.ListAccessRules(conn.BotID)
	if err != nil {
		return nil
	}
	var ids []string
	for _, r := range rules {
		if r.Source == conn.Kind && r.MayDecide && r.NamesPerson() {
			ids = append(ids, strings.TrimSpace(r.Principal))
		}
	}
	return ids
}

// AskerDecides reports whether the running turn of a session answers a person who may decide in the chat and for whom the bot works everywhere, in a conversation with the bot alone and to words of their own. The rules are read again for each request, so a right that the owner takes away during the turn is gone at once. After a restart of the daemon nobody is known, so then it does not.
func (s *Service) AskerDecides(a protocol.SessionSnapshot) bool {
	if a.Labels[chatLabel] == "" || GroupChat(a) != "" {
		return false
	}
	ref, asked := s.chatOfTurn(a)
	connID, _, ok := parseChatRef(ref)
	if !asked || !ok {
		return false
	}
	s.chats.mu.Lock()
	run := s.chats.runs[connID]
	var who chatapp.Person
	alone := run != nil && run.alone[ref]
	if alone {
		who = run.asked[ref]
	}
	s.chats.mu.Unlock()
	if !alone || who.ID == "" {
		return false
	}
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok || !conn.Enabled || !slices.Contains(s.chatDeciders(conn), who.ID) {
		return false
	}
	all, err := s.reachesAll(conn, who)
	return err == nil && all
}

// chatRequest is the oldest request of a session as a message for its chat, or an error when it has to be decided in Kaji.
func chatRequest(kind protocol.BotConnectorKind, a protocol.SessionSnapshot) (*chatAsk, string, error) {
	ask := &chatAsk{code: rand.Text()[:chatCodeLength]}
	if len(a.PendingPermissions) == 0 {
		if len(a.PendingQuestions) == 0 {
			return nil, "", errNotInChat
		}
		q := a.PendingQuestions[0]
		// An approved plan lets the session work in another mode, and an agent can ask for leave with a question as well.
		if !q.Open || q.Kind != "question" || len(q.Questions) == 0 || slices.ContainsFunc(q.Questions, func(i protocol.SessionQuestionItem) bool { return i.Secret }) {
			return nil, "", errNotInChat
		}
		ask.request, ask.question = q.ID, &q
		if !ask.showable(kind) {
			return nil, "", errNotInChat
		}
		return ask, ask.asks(kind), nil
	}
	p := a.PendingPermissions[0]
	what, err := permissionText(kind, p)
	if err != nil {
		return nil, "", err
	}
	ask.request, ask.subject, ask.shown = p.ID, cmp.Or(p.Command, p.FilePath, p.ToolName), what
	text := toolName(kind, p.ToolName) + " waits for approval:\n\n" + chatBlock(kind, what) +
		"\n\nReply with /approve " + ask.code + " to allow exactly this, once, or with /deny " + ask.code + " to refuse it."
	return ask, text, nil
}

// permissionText is all that a permission would allow. It fails for what a chat cannot show whole or could show as something else.
func permissionText(kind protocol.BotConnectorKind, p protocol.SessionPermissionRequest) (string, error) {
	// What no provider vouches for is not understood here, and nobody should approve it without Kaji.
	if !p.Whole || !isPlainToolName(p.ToolName) {
		return "", errNotInChat
	}
	var lead string
	var rest map[string]any
	if p.Command != "" {
		lead = p.Command
		if len(p.Input) > 0 {
			for k, v := range p.Input {
				if k == "description" {
					continue
				}
				if k == "command" {
					if text, ok := v.(string); ok && text == p.Command {
						continue
					}
				}
				if rest == nil {
					rest = make(map[string]any, len(p.Input))
				}
				rest[k] = v
			}
		}
	} else {
		if len(p.Input) > 0 {
			rest = maps.Clone(p.Input)
		}
		if p.FilePath != "" {
			shown := false
			for _, v := range rest {
				if text, ok := v.(string); ok && text == p.FilePath {
					shown = true
					break
				}
			}
			if !shown {
				lead = p.FilePath
			}
		}
	}
	text := lead
	if len(rest) > 0 {
		raw, err := yaml.Marshal(rest)
		if err != nil {
			return "", err
		}
		yamlText := strings.TrimSpace(string(raw))
		if text != "" {
			text = text + "\n\n" + yamlText
		} else {
			text = yamlText
		}
	}
	if text == "" || !showablePermission(kind, text) {
		return "", errNotInChat
	}
	return text, nil
}

// showablePermission combines rune count limit, showable check, and twin-free check in a single pass.
func showablePermission(kind protocol.BotConnectorKind, text string) bool {
	if strings.Contains(text, "```") || (kind == protocol.BotConnectorFeishu || kind == protocol.BotConnectorLark) && hasFeishuFormat(text) {
		return false
	}
	var last rune
	runes, blank, spaces := 0, 0, 0
	for _, r := range text {
		runes++
		if runes > chatRequestLimit {
			return false
		}
		switch {
		case r == '\n':
			blank, spaces = blank+1, 0
		case r == ' ':
			spaces++
		case r == '\t':
			spaces += 8
		case r < 0x80:
			if r <= ' ' || r >= 0x7f {
				return false
			}
			blank, spaces = 0, 0
		case twin(r):
			return false
		case plainNonASCII(r), r == '\ufe0f' && isPicture(last):
			blank, spaces = 0, 0
		default:
			return false
		}
		if blank > chatBlankLines || spaces >= chatBlankSpaces {
			return false
		}
		last = r
	}
	return true
}

// showable reports whether a chat shows text whole and as it is. It knows the letters and signs that people see as what they are. All others are left to Kaji, and so are a word that mixes alphabets, a gap that pushes the rest out of sight, and what the service takes for formatting.
func showable(kind protocol.BotConnectorKind, text string) bool {
	if strings.Contains(text, "```") || (kind == protocol.BotConnectorFeishu || kind == protocol.BotConnectorLark) && hasFeishuFormat(text) {
		return false
	}
	var last rune
	blank, spaces := 0, 0
	wordHasTwin, wordHasLatin := false, false
	for _, r := range text {
		switch {
		case r == '\n':
			blank, spaces = blank+1, 0
			wordHasTwin, wordHasLatin = false, false
		case r == ' ':
			spaces++
			wordHasTwin, wordHasLatin = false, false
		case r == '\t':
			spaces += 8
			wordHasTwin, wordHasLatin = false, false
		case r < 0x80:
			if r <= ' ' || r >= 0x7f {
				return false
			}
			blank, spaces = 0, 0
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
				if wordHasTwin {
					return false
				}
				wordHasLatin = true
			}
		case twin(r):
			if !unicode.IsLetter(r) || wordHasLatin {
				return false
			}
			blank, spaces = 0, 0
			wordHasTwin = true
		case plainNonASCII(r):
			if unicode.Is(unicode.Latin, r) {
				if wordHasTwin {
					return false
				}
				wordHasLatin = true
			}
			blank, spaces = 0, 0
		case r == '\ufe0f' && isPicture(last):
			blank, spaces = 0, 0
		default:
			return false
		}
		if blank > chatBlankLines || spaces >= chatBlankSpaces {
			return false
		}
		last = r
	}
	return true
}

// plain reports whether r is a letter or sign that everybody sees as what it is.
func plain(r rune) bool {
	if r < 0x80 {
		return r > ' ' && r < 0x7f
	}
	if twin(r) {
		return unicode.IsLetter(r)
	}
	return plainNonASCII(r)
}

func plainNonASCII(r rune) bool {
	switch {
	case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
		return false
	case unicode.Is(unicode.Latin, r):
		// Four letters of African languages look like lines and an exclamation mark.
		return unicode.IsLetter(r) && (r < 0x1c0 || r > 0x1c3 && r < 0x250 || r >= 0x1e00 && r < 0x1f00)
	case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
		return unicode.IsLetter(r)
	case isPicture(r):
		return true
	}
	switch r {
	case 'ー', '、', '。', '・', '「', '」', '『', '』', '（', '）', '【', '】',
		'！', '？', '：', '；', '，', '～', '…', '–', '—', '‘', '’', '“', '”',
		'«', '»', '·', '•', '°', '€', '£', '¥', '§', '×', '÷', '±':
		return true
	}
	return false
}

// isPicture reports whether r is one of the signs and pictures that a selector can color.
func isPicture(r rune) bool {
	return unicode.IsSymbol(r) && (r >= 0x2190 && r < 0x2200 || r >= 0x2600 && r < 0x27c0 || r >= 0x1f300 && r < 0x1fb00)
}

// twin reports whether r is from an alphabet with letters that look like Latin ones. Such a letter can make another command or address of what looks like a known one, so a permission with one is left to Kaji. In a question it may stand in words of its own.
func twin(r rune) bool { return unicode.In(r, unicode.Cyrillic, unicode.Greek) }

// toolName shows the name of a tool as it is where the service would format it.
func toolName(kind protocol.BotConnectorKind, name string) string {
	if showsMarkdown(kind) {
		return "`" + name + "`"
	}
	return name
}

// chatBlock sets text apart as code where the service shows Markdown.
func chatBlock(kind protocol.BotConnectorKind, text string) string {
	if showsMarkdown(kind) {
		return "```\n" + text + "\n```"
	}
	return text
}

func showsMarkdown(kind protocol.BotConnectorKind) bool {
	return kind == protocol.BotConnectorTelegram || kind == protocol.BotConnectorDiscord
}

// showable reports whether the chat shows all questions as they are. A choice stays on its line, so that it cannot pass for another one.
func (k *chatAsk) showable(kind protocol.BotConnectorKind) bool {
	return !slices.ContainsFunc(k.question.Questions, func(q protocol.SessionQuestionItem) bool {
		return !showable(kind, q.Question) || slices.ContainsFunc(q.Options, func(o protocol.SessionQuestionOption) bool {
			line := o.Label + " " + o.Description
			return strings.Contains(line, "\n") || !showable(kind, line)
		})
	})
}

// asks is the message about the question that is not answered yet.
func (k *chatAsk) asks(kind protocol.BotConnectorKind) string {
	item := k.question.Questions[k.at]
	k.subject = item.Question
	var b strings.Builder
	b.WriteString(item.Question)
	if len(item.Options) > 0 {
		b.WriteString("\n")
	}
	for i, o := range item.Options {
		fmt.Fprintf(&b, "\n%d: %s", i+1, o.Label)
		if o.Description != "" {
			b.WriteString(" – " + o.Description)
		}
	}
	text := chatBlock(kind, b.String())
	b.Reset()
	b.WriteString(text + "\n\nReply with /answer " + k.code)
	switch {
	case item.MultiSelect && len(item.Options) > 0:
		b.WriteString(" with the numbers, as in 1 2")
	case len(item.Options) > 0:
		b.WriteString(" with the number")
	default:
		b.WriteString(" and your answer")
	}
	if len(item.Options) > 0 && !item.OptionsOnly {
		b.WriteString(", or in your own words")
	}
	b.WriteString(". An answer without the command counts as well.")
	return b.String()
}

// choice turns the numbers of options in text into the options. ok is false when the question takes no other answer.
func choice(item protocol.SessionQuestionItem, text string) (answer string, ok bool) {
	if len(item.Options) == 0 {
		return text, text != ""
	}
	var picked []string
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' || r == '、' }) {
		n, err := strconv.Atoi(word)
		if err != nil || n < 1 || n > len(item.Options) {
			return text, text != "" && !item.OptionsOnly
		}
		if label := item.Options[n-1].Label; !slices.Contains(picked, label) {
			picked = append(picked, label)
		}
	}
	if len(picked) == 0 || len(picked) > 1 && !item.MultiSelect {
		return "", false
	}
	return strings.Join(picked, ", "), true
}

// answerPlainly takes a message without a command as the answer to the question that its conversation waits for. Otherwise it would queue behind the very turn that waits for it. An approval always needs its code. ok is false when the message is not an answer.
func (s *Service) answerPlainly(conn protocol.BotConnector, m chatapp.Message, conversation string) (said string, ok bool) {
	if m.Relayed || m.Text == "" || len(m.Files) > 0 || !slices.Contains(s.chatDeciders(conn), m.From.ID) {
		return "", false
	}
	// A conversation from before /new gets no plain answers.
	a, ok := s.chatSession(conversation, func(protocol.SessionSnapshot) bool { return true })
	if !ok {
		return "", false
	}
	code := ""
	s.chats.mu.Lock()
	ask := s.chats.asks[a.ID]
	if ask != nil && ask.unsent && ask.conversation == conversation {
		s.chats.mu.Unlock()
		// These words answer nothing, as their writer was not asked. The chat works again, so it is asked now.
		go s.askInChat(a.ID)
		return "", false
	}
	if ask != nil && ask.question != nil && ask.conversation == conversation {
		code = ask.code
	}
	s.chats.mu.Unlock()
	if code == "" || !ask.stillWaits(conn.Kind, a) {
		return "", false
	}
	said = s.decideInChat(conn, m.From, conversation, "/answer", code+" "+m.Text)
	return said, said != chatAskGone
}

// decideInChat takes /approve, /deny and /answer, and returns what to say.
func (s *Service) decideInChat(conn protocol.BotConnector, from chatapp.Person, conversation, command, rest string) string {
	// The question comes before the code, so that nobody else learns whether something waits.
	if !slices.Contains(s.chatDeciders(conn), from.ID) {
		return "Only people whom the owner allowed to can decide this here."
	}
	code, text, _ := strings.Cut(rest, " ")
	text = strings.TrimSpace(text)
	s.chats.mu.Lock()
	var id string
	var ask *chatAsk
	for sessionID, k := range s.chats.asks {
		if code != "" && k.conversation == conversation && strings.EqualFold(k.code, code) {
			id, ask = sessionID, k
		}
	}
	if ask == nil || (ask.question != nil) != (command == "/answer") {
		s.chats.mu.Unlock()
		return chatAskGone
	}
	answer := ""
	if ask.question != nil {
		var ok bool
		if answer, ok = choice(ask.question.Questions[ask.at], text); !ok {
			s.chats.mu.Unlock()
			return "Answer with the number of a choice."
		}
	}
	// It counts once: whoever comes next finds nothing under this code.
	taken := *ask
	taken.code, taken.unsent = "", false
	s.chats.asks[id] = &taken
	s.chats.mu.Unlock()

	snap, ok := s.deps.Sessions.Get(id)
	if !ok || !ask.stillWaits(conn.Kind, snap) {
		return chatAskGone
	}
	note := protocol.ChatAnswer{Service: conn.Kind, Person: firstNonEmpty(outsideName(from.Name), outsideName(from.Username)), PersonID: from.ID, Subject: ask.subject, Answer: answer}
	said := "Allowed once."
	var err error
	switch command {
	case "/approve":
		note.Decision = protocol.ChatAllowed
		done := s.record(note, id, ask.request, protocol.AccessAllowedOnce)
		err = s.deps.Sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: ask.request, Decision: protocol.PermissionAllowOnce})
		done(err)
	case "/deny":
		note.Decision, said = protocol.ChatDenied, "Refused."
		done := s.record(note, id, ask.request, protocol.AccessDenied)
		err = s.deps.Sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: ask.request, Decision: protocol.PermissionDeny, Message: text})
		done(err)
	default:
		note.Decision, said = protocol.ChatAnswered, "Answered."
		item := ask.question.Questions[ask.at]
		answers := maps.Clone(ask.answers)
		if answers == nil {
			answers = map[string]string{}
		}
		answers[cmp.Or(item.Header, item.Question)] = answer
		if ask.at+1 < len(ask.question.Questions) {
			s.noteDecision(id, note)
			next := *ask
			next.at, next.answers, next.code, next.unsent = ask.at+1, answers, rand.Text()[:chatCodeLength], false
			said = s.withoutSecrets(snap, next.asks(conn.Kind))
			s.chats.mu.Lock()
			s.chats.asks[id] = &next
			s.chats.mu.Unlock()
			return said
		}
		done := s.record(note, id, ask.request, protocol.AccessAnswered)
		err = s.deps.Sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: id, QuestionID: ask.request, Approved: true, Answers: answers})
		done(err)
	}
	if err != nil {
		return chatAskGone
	}
	s.noteDecision(id, note)
	return said
}

// record prepares the entry of the access log for what somebody decides in a chat.
func (s *Service) record(a protocol.ChatAnswer, sessionID, request string, action protocol.AccessAction) func(error) {
	if s.deps.Record == nil {
		return func(error) {}
	}
	return s.deps.Record(protocol.AccessActor{Person: a.Who(), Service: a.Service}, protocol.AccessLogEntry{Action: action, SessionID: sessionID, Target: request})
}

// noteDecision writes into the conversation who decided what.
func (s *Service) noteDecision(sessionID string, a protocol.ChatAnswer) {
	if snap, ok := s.deps.Sessions.Get(sessionID); ok {
		a.Answer = s.withoutSecrets(snap, a.Answer)
	}
	if err := s.deps.Sessions.Note(sessionID, protocol.TimelineItem{Severity: "info", Text: a.Text(), ChatAnswer: &a}); err != nil {
		slog.Warn("bots: a decision from a chat could not be noted", "session", sessionID, "person", a.PersonID, "decision", a.Decision, "error", err)
	}
}
