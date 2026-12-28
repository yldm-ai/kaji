//go:build !js

package bots

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/yldm-ai/kaji/packages/daemon/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	chatCodeLength = 4
	// chatRequestLimit is the longest command or change that a chat shows. A longer one is decided in Kaji, because nobody may approve what they did not see whole.
	chatRequestLimit = 1500
	// More empty lines or spaces than these push what comes next out of sight.
	chatBlankLines  = 3
	chatBlankSpaces = 40
)

// plainName is the name of a tool that a chat shows. Some agents write a sentence there.
var plainName = regexp.MustCompile(`^[A-Za-z0-9_ .-]{1,64}$`)

// feishuFormat matches what Feishu and Lark show formatted in a plain message: a link with other words, a person, and bold, slanted or struck letters.
var feishuFormat = regexp.MustCompile(`\]\(|</?(at|a|b|i|u|s)\b|\*\*`)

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
	if asked && len(s.chatDeciders(conn)) > 0 {
		ask, text, err = chatRequest(conn.Kind, a)
	}
	if err != nil {
		s.sendChat(run, connID, to, "This waits for an answer in Kaji.")
		return
	}
	ask.conversation = chatConversation(connID, to)
	s.chats.mu.Lock()
	if old := s.chats.asks[a.ID]; old != nil && old.request == ask.request {
		s.chats.mu.Unlock()
		return
	}
	s.chats.asks[a.ID] = ask
	s.chats.mu.Unlock()
	s.sendChat(run, connID, to, s.withoutSecrets(a, text))
}

func (s *Service) withoutSecrets(a protocol.SessionSnapshot, text string) string {
	if s.deps.RedactOutput == nil {
		return text
	}
	return s.deps.RedactOutput(s.secretsOf(a), text)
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

// stillWaits reports whether the session waits for exactly what the chat was asked about. An agent can use the ID of a request again.
func (k *chatAsk) stillWaits(kind protocol.BotConnectorKind, a protocol.SessionSnapshot) bool {
	if k.question != nil {
		return slices.ContainsFunc(a.PendingQuestions, func(q protocol.SessionQuestionRequest) bool {
			return q.ID == k.request && reflect.DeepEqual(q.Questions, k.question.Questions)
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
	if !p.Whole || !plainName.MatchString(p.ToolName) {
		return "", errNotInChat
	}
	rest := maps.Clone(p.Input)
	var parts []string
	if p.Command != "" {
		parts = append(parts, p.Command)
		if text, ok := rest["command"].(string); ok && text == p.Command {
			delete(rest, "command")
		}
		// The agent only says there what the command is for.
		delete(rest, "description")
	} else if p.FilePath != "" {
		shown := false
		for _, v := range rest {
			text, ok := v.(string)
			shown = shown || ok && text == p.FilePath
		}
		if !shown {
			parts = append(parts, p.FilePath)
		}
	}
	if len(rest) > 0 {
		raw, err := yaml.Marshal(rest)
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.TrimSpace(string(raw)))
	}
	text := strings.Join(parts, "\n\n")
	if text == "" || utf8.RuneCountInString(text) > chatRequestLimit || !showable(kind, text) || strings.ContainsFunc(text, twin) {
		return "", errNotInChat
	}
	return text, nil
}

// showable reports whether a chat shows text whole and as it is. It knows the letters and signs that people see as what they are. All others are left to Kaji, and so are a word that mixes alphabets, a gap that pushes the rest out of sight, and what the service takes for formatting.
func showable(kind protocol.BotConnectorKind, text string) bool {
	if strings.Contains(text, "```") || (kind == protocol.BotConnectorFeishu || kind == protocol.BotConnectorLark) && feishuFormat.MatchString(text) {
		return false
	}
	var last rune
	blank, spaces := 0, 0
	for _, r := range text {
		switch {
		case r == '\n':
			blank, spaces = blank+1, 0
		case r == ' ':
			spaces++
		case r == '\t':
			spaces += 8
		case plain(r), r == '\ufe0f' && isPicture(last):
			blank, spaces = 0, 0
		default:
			return false
		}
		if blank > chatBlankLines || spaces >= chatBlankSpaces {
			return false
		}
		last = r
	}
	return !slices.ContainsFunc(strings.Fields(text), func(word string) bool {
		return strings.ContainsFunc(word, twin) && strings.ContainsFunc(word, func(r rune) bool { return unicode.Is(unicode.Latin, r) })
	})
}

// plain reports whether r is a letter or sign that everybody sees as what it is.
func plain(r rune) bool {
	switch {
	case r < 0x80:
		return r > ' ' && r < 0x7f
	case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
		return false
	case unicode.Is(unicode.Latin, r):
		// Four letters of African languages look like lines and an exclamation mark.
		return unicode.IsLetter(r) && (r < 0x1c0 || r > 0x1c3 && r < 0x250 || r >= 0x1e00 && r < 0x1f00)
	case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul), twin(r):
		return unicode.IsLetter(r)
	}
	return isPicture(r) || strings.ContainsRune("ー、。・「」『』（）【】！？：；，～…–—‘’“”«»·•°€£¥§×÷±", r)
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

// decideInChat takes /approve, /deny and /answer, and returns what to say.
func (s *Service) decideInChat(conn protocol.BotConnector, from chatapp.Person, conversation, command, rest string) string {
	// The question comes before the code, so that nobody else learns whether something waits.
	if !slices.Contains(s.chatDeciders(conn), from.ID) {
		return "Only people whom the owner allowed to can decide this here."
	}
	code, text, _ := strings.Cut(rest, " ")
	text = strings.TrimSpace(text)
	const gone = "Nothing waits for this answer anymore."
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
		return gone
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
	taken.code = ""
	s.chats.asks[id] = &taken
	s.chats.mu.Unlock()

	snap, ok := s.deps.Sessions.Get(id)
	if !ok || !ask.stillWaits(conn.Kind, snap) {
		return gone
	}
	note := protocol.ChatAnswer{Service: conn.Kind, Person: firstNonEmpty(outsideName(from.Name), outsideName(from.Username)), PersonID: from.ID, Subject: ask.subject, Answer: answer}
	said := "Allowed once."
	var err error
	switch command {
	case "/approve":
		note.Decision = protocol.ChatAllowed
		err = s.deps.Sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: ask.request, Decision: protocol.PermissionAllowOnce})
	case "/deny":
		note.Decision, said = protocol.ChatDenied, "Refused."
		err = s.deps.Sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: ask.request, Decision: protocol.PermissionDeny, Message: text})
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
			next.at, next.answers, next.code = ask.at+1, answers, rand.Text()[:chatCodeLength]
			said = s.withoutSecrets(snap, next.asks(conn.Kind))
			s.chats.mu.Lock()
			s.chats.asks[id] = &next
			s.chats.mu.Unlock()
			return said
		}
		err = s.deps.Sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: id, QuestionID: ask.request, Approved: true, Answers: answers})
	}
	if err != nil {
		return gone
	}
	s.noteDecision(id, note)
	return said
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
