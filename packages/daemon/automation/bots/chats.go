//go:build !js

package bots

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatLabel names the conversation in a chat service that a session continues.
	chatLabel = "kaji.bot_chat"
	// chatDueLabel is the message a session still owes an answer to. A turn that goes on after a restart has no message of its own.
	chatDueLabel = "kaji.bot_chat_due"
	chatPrefix   = "chat:"

	chatRetry = time.Minute
	// chatRetryUnknown keeps a bot that is always turned away far from the number of logins a day after which Discord withdraws its token.
	chatRetryUnknown = 15 * time.Minute
	chatSendLimit    = 5 * time.Minute
	senderNameLimit  = 5 * time.Second
	typingEvery      = 4 * time.Second
	typingLongest    = 30 * time.Minute
	// markLimit and unmarkLimit are short, because the end of the daemon waits for them.
	markLimit        = 5 * time.Second
	unmarkLimit      = 3 * time.Second
	refusedPerChat   = 5
	outsideNameLimit = 64
	// refusedNotice gathers the news about people who were not answered, because strangers can write as fast as they like.
	refusedNotice = 300 * time.Millisecond
)

// chats receives and answers what people write to the bots in chat services.
type chats struct {
	// retry is the first wait before a connector that was turned away tries again.
	retry time.Duration
	mu    sync.Mutex
	runs  map[string]*chatRun
	// problems says per connector why it receives nothing.
	problems map[string]string
	// refused are per connector the last people it did not answer, newest first.
	refused map[string][]protocol.BotConnectorCaller
	// telling marks the connectors whose clients hear about refused soon.
	telling map[string]bool
	// plugins is per connector of a plugin the problem that the clients know.
	plugins map[string]string
	// answered is per session the last turn whose answer went out: a turn is reported once more after a compaction.
	answered map[string]string
	// asks are per session the request that its chat can answer.
	asks map[string]*chatAsk
	// halted are the sessions whose turn a chat stopped. The command was answered, so the turn's end is not reported to the chat as well.
	halted map[string]bool
	done   sync.WaitGroup
}

type chatRun struct {
	app chatapp.App
	// login is what the run signed in with. Another one starts a new run.
	login  chatLogin
	ctx    context.Context
	cancel context.CancelFunc
	// url is the page of the bot in the service, once it is connected.
	url string
	// typing stops showing, per message, that an answer is being written.
	typing map[string]context.CancelFunc
	// asked is who wrote each message that is not answered yet. After a restart nobody is known.
	asked map[string]chatapp.Person
	// alone are the messages of asked that their sender wrote, not only passed on, in a conversation with the bot alone.
	alone map[string]bool
	// flooded are the chats that were told that they write too much, until a message goes through again.
	flooded map[string]bool
}

type chatLogin struct {
	kind        protocol.BotConnectorKind
	app, secret string
}

func (s *Service) newChatApp(kind protocol.BotConnectorKind, login chatLogin) chatapp.App {
	switch kind {
	case protocol.BotConnectorDiscord:
		return chatapp.NewDiscord(login.secret, s.deps.ChatServer)
	case protocol.BotConnectorFeishu:
		return chatapp.NewFeishu(login.app, login.secret, s.deps.ChatServer)
	case protocol.BotConnectorLark:
		return chatapp.NewLark(login.app, login.secret, s.deps.ChatServer)
	case protocol.BotConnectorDingTalk:
		return chatapp.NewDingTalk(login.app, login.secret, s.deps.ChatServer)
	}
	return chatapp.NewTelegram(login.secret, s.deps.ChatServer)
}

// syncChats connects the bots that have a chat connector switched on, and disconnects the others.
func (s *Service) syncChats() {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	select {
	case <-s.stopCh:
		return
	default:
	}
	want := map[string]protocol.BotConnector{}
	logins := map[string]chatLogin{}
	apps := map[string]chatapp.App{}
	if s.botsEnabled() && s.deps.Sessions != nil {
		list, err := s.deps.Store.ListBots()
		if err != nil {
			return
		}
		for _, b := range list {
			if b.Paused {
				continue
			}
			conns, err := s.deps.Store.ListBotConnectors(b.ID)
			if err != nil {
				return
			}
			for _, c := range conns {
				if !c.Kind.ChatService() || !c.Enabled {
					continue
				}
				if c.Kind == protocol.BotConnectorPlugin {
					app, _, problem, err := s.pluginChats(c.AppID)
					if err != nil {
						return
					}
					if problem == "" {
						want[c.ID], logins[c.ID], apps[c.ID] = c, chatLogin{c.Kind, c.AppID, ""}, app
					}
					continue
				}
				if _, token, ok, err := s.connector(c.ID); err != nil {
					slog.Warn("read the token of a bot's connector", "connector", c.ID, "err", err)
				} else if ok && token != "" {
					want[c.ID], logins[c.ID] = c, chatLogin{c.Kind, c.AppID, token}
				}
			}
		}
	}
	for id, run := range s.chats.runs {
		if _, ok := want[id]; !ok || run.login != logins[id] {
			run.cancel()
			delete(s.chats.runs, id)
			delete(s.chats.problems, id)
		}
	}
	for id, c := range want {
		if s.chats.runs[id] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		app := apps[id]
		if app == nil {
			app = s.newChatApp(c.Kind, logins[id])
		}
		run := &chatRun{app: app, login: logins[id], ctx: ctx, cancel: cancel, typing: map[string]context.CancelFunc{}, asked: map[string]chatapp.Person{}, alone: map[string]bool{}, flooded: map[string]bool{}}
		s.chats.runs[id] = run
		s.chats.done.Go(func() { s.listen(run, id) })
	}
}

func (s *Service) closeChats() {
	s.chats.mu.Lock()
	for id, run := range s.chats.runs {
		run.cancel()
		delete(s.chats.runs, id)
	}
	s.chats.mu.Unlock()
	s.chats.done.Wait()
}

func (s *Service) listen(run *chatRun, connID string) {
	ctx, refused := run.ctx, s.chats.retry
	for {
		err := run.app.Listen(ctx, func(a chatapp.Account) {
			refused = s.chats.retry
			s.setChatProblem(run, connID, "")
			s.nameChatAccount(run, connID, a)
		}, func(m chatapp.Message) { s.receiveChat(run, connID, m) })
		if ctx.Err() != nil || err == nil {
			return
		}
		problem, wait := "", chatRetryUnknown
		switch {
		case errors.Is(err, chatapp.ErrToken):
			problem, wait = protocol.BotConnectorProblemToken, refused
			refused = min(2*refused, chatRetryUnknown)
		case errors.Is(err, chatapp.ErrNoBot):
			problem, wait = protocol.BotConnectorProblemNoBot, s.chats.retry
		case errors.Is(err, chatapp.ErrTaken):
			problem, wait = protocol.BotConnectorProblemTaken, s.chats.retry
		}
		s.setChatProblem(run, connID, problem)
		slog.Warn("bots: a chat connector receives no messages", "connector", connID, "error", err)
		if errors.Is(err, chatapp.ErrToken) && !run.login.kind.NeedsApp() {
			// Only another token helps, and saving one starts over. An app may be refused only until its owner has switched it on or published it.
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (s *Service) setChatProblem(run *chatRun, connID, problem string) {
	s.chats.mu.Lock()
	changed := s.chats.runs[connID] == run && s.chats.problems[connID] != problem
	if changed {
		s.chats.problems[connID] = problem
	}
	s.chats.mu.Unlock()
	if changed {
		s.chatChanged(connID)
	}
}

// chatChanged tells the clients to read the connectors of the bot again.
func (s *Service) chatChanged(connID string) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return
	}
	if b, err := s.GetBot(conn.BotID); err == nil {
		s.emitBot(&b, b.ID, false)
	}
}

func (s *Service) nameChatAccount(run *chatRun, connID string, a chatapp.Account) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return
	}
	name := a.Name
	if name == "" {
		b, err := s.GetBot(conn.BotID)
		if err != nil {
			return
		}
		name = b.Name
	}
	s.chats.mu.Lock()
	if s.chats.runs[connID] != run {
		// Another login took its place, and names its own account.
		s.chats.mu.Unlock()
		return
	}
	linked := run.url != a.URL
	run.url = a.URL
	named, err := s.deps.Store.UpdateBotConnector(connID, func(c *protocol.BotConnector) bool {
		changed := c.AccountLabel != name
		c.AccountLabel = name
		return changed
	})
	s.chats.mu.Unlock()
	if err != nil {
		slog.Warn("bots: the account of a chat connector could not be saved", "connector", connID, "error", err)
	}
	if linked || named {
		s.chatChanged(connID)
	}
}

// withChatState adds what only the running daemon knows about chat connectors.
func (s *Service) withChatState(conns []protocol.BotConnector) []protocol.BotConnector {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for i, c := range conns {
		conns[i].Problem, conns[i].Refused = s.chats.problems[c.ID], slices.Clone(s.chats.refused[c.ID])
		if run := s.chats.runs[c.ID]; run != nil {
			conns[i].OpenURL = run.url
		}
		if c.Kind == protocol.BotConnectorPlugin {
			_, name, problem, err := s.pluginChats(c.AppID)
			if err != nil {
				continue
			}
			conns[i].Problem = problem
			if name != "" {
				conns[i].AccountLabel = outsideName(name)
			}
		}
	}
	return conns
}

// receiveChat gives a message to the bot. Whoever is not allowed to ask gets no answer: the bot does not show that it is there.
func (s *Service) receiveChat(run *chatRun, connID string, m chatapp.Message) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok || !conn.Enabled {
		return
	}
	if conn.ChannelOrRepo != "" && conn.ChannelOrRepo != m.Chat {
		return
	}
	who := chatAsker(conn, m)
	allowed, err := s.chatCallerAllowed(conn, who)
	if err != nil {
		slog.Warn("bots: read who may ask", "connector", connID, "error", err)
		return
	}
	if !allowed {
		if who.Name == "" {
			who.Name = s.refusedName(run, connID, who.ID, m.Message)
		}
		s.noteRefused(connID, who)
		return
	}
	ref := chatRef(connID, m.Address)
	fresh, err := s.deps.Store.ClaimWebhookDelivery(connID, ref, time.Now(), schedule.WebhookReceiptTTL)
	if err != nil || !fresh {
		return
	}
	all, err := s.reachesAll(conn, who)
	if err != nil {
		slog.Warn("bots: read how far a bot goes for somebody", "connector", connID, "error", err)
		return
	}
	s.rememberChat(conn, m, who)
	conversation := chatConversation(connID, m.Address)
	limit := "bot:" + connID
	if conn.Kind == protocol.BotConnectorPlugin {
		limit += ":" + m.Chat
	}
	flooded := s.deps.Admit != nil && !s.deps.Admit(limit)
	s.chats.mu.Lock()
	told := run.flooded[m.Chat]
	if flooded {
		run.flooded[m.Chat] = true
	} else {
		delete(run.flooded, m.Chat)
	}
	s.chats.mu.Unlock()
	home := chatAddress(connID, chatHome(conn.Kind, m.Address))
	command, rest, _ := strings.Cut(m.Text, " ")
	rest = strings.TrimSpace(rest)
	say := func(text string) {
		if s.sendChat(run, connID, m.Address, text) != nil {
			s.askUnsent(conversation, text)
		}
	}
	switch {
	case flooded && told:
	case flooded:
		say("Too many messages at once. Try again in a minute.")
	case m.Text == "/start", m.Text == "/help":
		say(chatHelp())
	case m.Text == "/new":
		s.endChat(conversation)
		say("New conversation.")
	case m.Text == "/stop":
		actor := protocol.AccessActor{
			Person:  firstNonEmpty(s.ruleName(conn, m.From), outsideName(m.From.Name), m.From.Username, m.From.ID),
			Service: conn.Kind,
		}
		if s.stopChat(run, conversation, actor) {
			say("Stopped.")
		} else {
			say("Nothing is running.")
		}
	case command == "/model":
		say(s.chooseModel(run.ctx, conn, who, conversation, home, rest))
	case command == "/approve", command == "/deny", command == "/answer":
		if m.Relayed {
			say("Only an answer that you write yourself counts.")
			return
		}
		say(s.decideInChat(conn, m.From, conversation, command, rest))
	case m.Text == "/threads":
		say(s.listThreads(conversation))
	case command == "/continue" && len(strings.Fields(rest)) < 2:
		say(s.continueThread(conn, conversation, home, rest))
	case m.Text == "" && len(m.Files) == 0:
		say("This kind of message cannot be read here.")
	default:
		if said, ok := s.answerPlainly(conn, m, conversation); ok {
			say(said)
			return
		}
		name := firstNonEmpty(s.ruleName(conn, m.From), outsideName(m.From.Name), m.From.Username, m.From.ID)
		where := ""
		if place := outsideName(m.Place); place != "" {
			where = " in " + place
		}
		service := connectorService(conn.Kind)
		s.chats.mu.Lock()
		run.asked[ref] = who
		if m.Place == "" && !m.Relayed {
			run.alone[ref] = true
		}
		s.chats.mu.Unlock()
		s.showTyping(run, ref, m.Address)
		done := func() {
			s.stopTyping(run, ref)
			s.askedBy(run, ref)
		}
		text, files := m.Text, []protocol.SessionAttachment(nil)
		if len(m.Files) > 0 {
			b, err := s.GetBot(conn.BotID)
			if err != nil {
				done()
				return
			}
			setup, err := s.chatSetup(home, "", b)
			if err != nil {
				done()
				return
			}
			var problem string
			if text, files, problem = s.readChatFiles(run.ctx, connID, setup, m); problem != "" {
				say(problem)
			}
			if text == "" && len(files) == 0 {
				done()
				return
			}
		}
		res, err := s.chat(run.ctx, protocol.BotChatRequest{
			BotID:          conn.BotID,
			Prompt:         fmt.Sprintf("%s message from %s%s:\n%s", service, name, where, cmp.Or(text, "(only files)")),
			Source:         string(conn.Kind) + ":" + outsideName(m.Chat),
			AskedBy:        name,
			UntrustedInput: true,
		}, &outsideMessage{conversation: conversation, chat: home, topic: cmp.Or(chatTopic(m.Text), "(only files)"), ref: ref, service: service, files: files, held: m.Place != "" || !all}, nil)
		if err != nil {
			slog.Warn("bots: a chat message could not be given to the bot", "connector", connID, "error", err)
			done()
			say("This cannot be answered right now.")
			return
		}
		if l := res.Session.Limits; l != nil && l.Stop != nil && l.Stop.Kind == protocol.LimitDay {
			s.stopTyping(run, ref)
			say("The budget for today is used up. This is answered tomorrow.")
		}
	}
}

func connectorService(kind protocol.BotConnectorKind) string {
	switch kind {
	case protocol.BotConnectorDiscord:
		return "Discord"
	case protocol.BotConnectorFeishu:
		return "Feishu"
	case protocol.BotConnectorLark:
		return "Lark"
	case protocol.BotConnectorDingTalk:
		return "DingTalk"
	case protocol.BotConnectorPlugin:
		// Not the name that the plugin gives its service, because this stands in the instructions of the bot.
		return "Plugin chat"
	}
	return "Telegram"
}

// chatAsker is who must be allowed for a message: the person who wrote it, and for a plugin the chat, because Kaji cannot tell whether the plugin names people rightly.
func chatAsker(conn protocol.BotConnector, m chatapp.Message) chatapp.Person {
	if conn.Kind != protocol.BotConnectorPlugin {
		return m.From
	}
	return chatapp.Person{
		ID:   protocol.PluginChatPrincipal(conn.AppID, m.Chat),
		Name: firstNonEmpty(outsideName(m.Place), outsideName(m.From.Name), m.Chat),
	}
}

// chatCallerAllowed checks Who Can Ask by the person's ID or user name. A rule for everybody counts only in one chat, because anyone in the world can write to such a bot.
func (s *Service) chatCallerAllowed(conn protocol.BotConnector, from chatapp.Person) (bool, error) {
	rules, err := s.ListAccessRules(conn.BotID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rules, func(r protocol.BotAccessRule) bool {
		if r.Source != conn.Kind {
			return false
		}
		everybody := strings.TrimSpace(r.Principal) == "*" && conn.ChannelOrRepo != "" && conn.Kind != protocol.BotConnectorPlugin
		return everybody || ruleNames(r, from)
	}), nil
}

// refusedName is the name of a person who was not answered. The service is asked only at their first message, because strangers can write as fast as they like.
func (s *Service) refusedName(run *chatRun, connID, id, message string) string {
	s.chats.mu.Lock()
	list := s.chats.refused[connID]
	i := slices.IndexFunc(list, func(c protocol.BotConnectorCaller) bool { return c.ID == id })
	if i >= 0 {
		defer s.chats.mu.Unlock()
		return list[i].Name
	}
	s.chats.mu.Unlock()
	ctx, cancel := context.WithTimeout(run.ctx, senderNameLimit)
	defer cancel()
	return outsideName(chatapp.SenderName(ctx, run.app, message))
}

// ruleNames reports whether a rule names the person by ID or user name.
func ruleNames(r protocol.BotAccessRule, from chatapp.Person) bool {
	who := strings.TrimSpace(r.Principal)
	if from.ID != "" && (who == from.ID || r.Source == protocol.BotConnectorSlack && strings.EqualFold(who, from.ID)) {
		return true
	}
	// A number alone is an ID. Discord lets people take the number of somebody else as their name.
	name, named := strings.CutPrefix(who, "@")
	return from.Username != "" && strings.EqualFold(name, from.Username) && (named || strings.Trim(name, "0123456789") != "")
}

func (s *Service) noteRefused(connID string, from chatapp.Person) {
	caller := protocol.BotConnectorCaller{ID: from.ID, Name: firstNonEmpty(from.Name, from.Username, from.ID), Username: from.Username}
	s.chats.mu.Lock()
	list := s.chats.refused[connID]
	known := slices.Contains(list, caller)
	if !known {
		list = slices.DeleteFunc(list, func(c protocol.BotConnectorCaller) bool { return c.ID == caller.ID })
		list = append([]protocol.BotConnectorCaller{caller}, list...)
		s.chats.refused[connID] = list[:min(len(list), refusedPerChat)]
	}
	tell := !known && !s.chats.telling[connID]
	if tell {
		s.chats.telling[connID] = true
	}
	s.chats.mu.Unlock()
	if !tell {
		return
	}
	s.chats.done.Go(func() {
		select {
		case <-s.stopCh:
			return
		case <-time.After(refusedNotice):
		}
		s.chats.mu.Lock()
		delete(s.chats.telling, connID)
		s.chats.mu.Unlock()
		s.chatChanged(connID)
	})
}

// forgetRefused drops a person who may ask now.
func (s *Service) forgetRefused(rule protocol.BotAccessRule) {
	whole := strings.TrimSpace(rule.Principal)
	who := strings.TrimPrefix(whole, "@")
	conns, err := s.deps.Store.ListBotConnectors(rule.BotID)
	if err != nil {
		return
	}
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for _, c := range conns {
		if c.Kind == rule.Source {
			s.chats.refused[c.ID] = slices.DeleteFunc(s.chats.refused[c.ID], func(p protocol.BotConnectorCaller) bool {
				return p.ID == who || p.ID == whole || p.Username != "" && strings.EqualFold(p.Username, who)
			})
		}
	}
}

// outsideMessage is a message from a chat service: the conversation it belongs to, whose session it continues, the chat whose settings it has, how it begins, its own reference, which becomes the ID of the session's message, and its files.
type outsideMessage struct {
	conversation, chat, topic, ref, service string
	files                                   []protocol.SessionAttachment
	// held is set when the bot may not go further than the project of the chat: others can read it, or the owner did not let the person who wrote reach everything.
	held bool
}

// chatPart keeps an ID with a colon in one piece where IDs are joined with colons.
var (
	chatPart  = strings.NewReplacer("%", "%25", ":", "%3A")
	chatWhole = strings.NewReplacer("%25", "%", "%3A", ":")
)

func escapeChatPart(s string) string {
	if strings.IndexByte(s, '%') < 0 && strings.IndexByte(s, ':') < 0 {
		return s
	}
	return chatPart.Replace(s)
}

func unescapeChatPart(s string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	return chatWhole.Replace(s)
}

func chatRef(connID string, a chatapp.Address) string {
	return chatPrefix + connID + ":" + escapeChatPart(a.Chat) + ":" + escapeChatPart(a.Thread) + ":" + escapeChatPart(a.Message)
}

func parseChatRef(ref string) (connID string, to chatapp.Address, ok bool) {
	rest, ok := strings.CutPrefix(ref, chatPrefix)
	if !ok {
		return "", chatapp.Address{}, false
	}
	connID, rest, ok = strings.Cut(rest, ":")
	if !ok {
		return "", chatapp.Address{}, false
	}
	chat, rest, ok := strings.Cut(rest, ":")
	if !ok {
		return "", chatapp.Address{}, false
	}
	thread, msg, ok := strings.Cut(rest, ":")
	if !ok || strings.IndexByte(msg, ':') >= 0 {
		return "", chatapp.Address{}, false
	}
	return connID, chatapp.Address{Chat: unescapeChatPart(chat), Thread: unescapeChatPart(thread), Message: unescapeChatPart(msg)}, true
}

// chatSession finds the session that continues a conversation with the bot as it is set now.
func (s *Service) chatSession(conversation string, fits func(protocol.SessionSnapshot) bool) (protocol.SessionSnapshot, bool) {
	list := s.deps.Sessions.List("", false)
	i := slices.IndexFunc(list, func(a protocol.SessionSnapshot) bool {
		return a.Labels[chatLabel] == conversation && !a.Archived && fits(a)
	})
	if i < 0 {
		return protocol.SessionSnapshot{}, false
	}
	return list[i], true
}

func (s *Service) askSession(id, prompt string, outside *outsideMessage) (protocol.SessionSnapshot, error) {
	labels := map[string]string{chatDueLabel: outside.ref, groupChatLabel: ""}
	if outside.held {
		labels[groupChatLabel] = outside.chat
	}
	// Before the message, because its turn may end at once.
	if _, err := s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: id, Labels: labels}); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	s.chats.mu.Lock()
	delete(s.chats.halted, id)
	s.chats.mu.Unlock()
	return s.deps.Sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: prompt, Attachments: outside.files, ClientMessageID: outside.ref, ActiveTurnBehavior: "queue", Automation: protocol.AutomationByBot})
}

// endChat makes the next message of a conversation start a new session. The old one stays, and still sends the answers it owes.
func (s *Service) endChat(conversation string) {
	for {
		a, ok := s.chatSession(conversation, func(protocol.SessionSnapshot) bool { return true })
		if !ok {
			return
		}
		if _, err := s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: a.ID, Labels: map[string]string{chatLabel: "", chatPastLabel: conversation}}); err != nil {
			return
		}
	}
}

// chatCommands are the commands of a chat besides /start and /help, as /help lists them.
var chatCommands = []struct{ name, does string }{
	{"/new", "starts a new conversation."},
	{"/stop", "stops what is running."},
	{"/threads", "lists the conversations before."},
	{"/continue", "goes back to the last one, or to one by its number."},
	{"/model", "lists the models and changes the one in use."},
}

func chatHelp() string {
	var b strings.Builder
	b.WriteString("Write what you want to ask.")
	for _, c := range chatCommands {
		b.WriteString("\n" + c.name + " " + c.does)
	}
	return b.String()
}

// stopChat ends what the conversation set going, drops its messages that still wait, and reports whether there was anything. A conversation that began anew can still owe it answers of the sessions before.
func (s *Service) stopChat(run *chatRun, conversation string, by protocol.AccessActor) bool {
	asked := chatPrefix + conversation + ":"
	stopped := false
	for _, a := range s.deps.Sessions.List("", false) {
		if a.Labels[chatLabel] != conversation && !strings.HasPrefix(a.Labels[chatDueLabel], asked) {
			continue
		}
		s.chats.mu.Lock()
		s.chats.halted[a.ID] = true
		s.chats.mu.Unlock()
		sessionStopped := false
		for _, q := range a.QueuedMessages {
			if strings.HasPrefix(q.ClientMessageID, asked) {
				if _, err := s.deps.Sessions.RemoveQueuedMessage(a.ID, q.ID); err == nil {
					stopped = true
					sessionStopped = true
				}
			}
		}
		if strings.HasPrefix(a.Labels[chatDueLabel], asked) {
			_, _ = s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: a.ID, Labels: map[string]string{chatDueLabel: ""}})
		}
		_, waits := s.deps.Sessions.PendingResume(a.ID)
		held := s.deps.Sessions.Stopped(a.ID)
		s.deps.Sessions.StopWork(a.ID)
		// A session with nothing to stop is not held.
		nowStopped := waits || !held && s.deps.Sessions.Stopped(a.ID)
		if (sessionStopped || nowStopped) && s.deps.Record != nil {
			s.deps.Record(by, protocol.AccessLogEntry{Action: protocol.AccessSessionStopped, SessionID: a.ID})(nil)
		}
		stopped = stopped || nowStopped
	}
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for ref, stop := range run.typing {
		if strings.HasPrefix(ref, asked) {
			stop()
			delete(run.typing, ref)
		}
	}
	maps.DeleteFunc(run.asked, func(ref string, _ chatapp.Person) bool { return strings.HasPrefix(ref, asked) })
	maps.DeleteFunc(run.alone, func(ref string, _ bool) bool { return strings.HasPrefix(ref, asked) })
	return stopped
}

// TurnCut answers for a turn that ended with the previous daemon, which nobody could hear.
func (s *Service) TurnCut(ev session.TurnSettled) {
	if ev.Session.Labels["kaji.bot_role"] == "incoming" {
		go s.answerChat(ev)
	}
}

// answerChat sends what a turn answered to the message in the chat service that asked for it.
func (s *Service) answerChat(ev session.TurnSettled) {
	due := ev.Session.Labels[chatDueLabel]
	if due == "" && ev.Session.Labels[chatLabel] == "" {
		return
	}
	var rows []protocol.TimelineRow
	if ev.TurnID != "" {
		var err error
		if rows, err = s.deps.Store.TurnRows(ev.Session.ID, ev.TurnID); err != nil {
			slog.Warn("bots: read the answer for a chat", "session", ev.Session.ID, "error", err)
			return
		}
	}
	ref := ""
	if i := slices.IndexFunc(rows, func(r protocol.TimelineRow) bool {
		return r.Item.Type == protocol.TimelineUserMessage && strings.HasPrefix(r.Item.ID, chatPrefix)
	}); i >= 0 {
		ref = rows[i].Item.ID
	} else if !ev.Continues && !slices.ContainsFunc(ev.Session.QueuedMessages, func(q protocol.QueuedMessage) bool { return q.ClientMessageID == due }) {
		// A message that still waits, for the next day or for its place, has no answer yet: this turn was asked in Kaji.
		ref = due
	}
	connID, to, ok := parseChatRef(ref)
	if !ok {
		return
	}
	s.chats.mu.Lock()
	again := ev.TurnID != "" && s.chats.answered[ev.Session.ID] == ev.TurnID || ev.Canceled && s.chats.halted[ev.Session.ID]
	s.chats.answered[ev.Session.ID] = ev.TurnID
	if ev.Canceled {
		delete(s.chats.halted, ev.Session.ID)
	}
	run := s.chats.runs[connID]
	s.chats.mu.Unlock()
	if again {
		return
	}
	text := groupReply(rows)
	switch {
	case ev.Canceled:
		text = "This was stopped."
	case ev.Failed:
		text = "Something went wrong. Kaji shows what happened."
	case text == "":
		text = "Done."
	default:
		// Empty when the bot chose to stay silent.
		text = protocol.WithoutSilentParts(text)
	}
	var files []string
	if !ev.Canceled && !ev.Failed {
		text, files = chatUploads(ev.Session.Cwd, chatFolder(ev.Session), text)
	}
	text = protocol.MaskKeys(s.withoutSecrets(ev.Session, text))
	if ref == due {
		_, _ = s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: ev.Session.ID, Labels: map[string]string{chatDueLabel: ""}})
	}
	if run != nil {
		s.stopTyping(run, ref)
		if who, known := s.askedBy(run, ref); known && !s.mayStillAsk(connID, who) {
			return
		}
		if text != "" {
			s.sendWith(run, connID, to, text, chatapp.SendAnswer)
		}
		s.sendChatFiles(run, connID, to, ev.Session, files)
	}
}

// askedBy takes out who wrote a message that is answered now.
func (s *Service) askedBy(run *chatRun, ref string) (chatapp.Person, bool) {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	who, ok := run.asked[ref]
	delete(run.asked, ref)
	delete(run.alone, ref)
	return who, ok
}

// ruleName is the name that the owner gave a person in Who Can Ask, or empty. It goes first, because the service may give no name and everybody chooses their own there.
func (s *Service) ruleName(conn protocol.BotConnector, who chatapp.Person) string {
	rules, err := s.ListAccessRules(conn.BotID)
	if err != nil {
		return ""
	}
	for _, r := range rules {
		if r.Source == conn.Kind && r.NamesPerson() && r.DisplayName != strings.TrimSpace(r.Principal) && ruleNames(r, who) {
			if n := outsideName(r.DisplayName); n != "" {
				return n
			}
		}
	}
	return ""
}

// mayStillAsk reports whether an answer may go to a person who could ask when the work began.
func (s *Service) mayStillAsk(connID string, who chatapp.Person) bool {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok {
		return false
	}
	allowed, err := s.chatCallerAllowed(conn, who)
	return err == nil && allowed
}

// sendChat writes words of Kaji, among them requests for approval, which show as they are.
func (s *Service) sendChat(run *chatRun, connID string, to chatapp.Address, text string) error {
	return s.sendWith(run, connID, to, text, func(ctx context.Context, app chatapp.App, to chatapp.Address, text string) error {
		return app.Send(ctx, to, text)
	})
}

func (s *Service) sendWith(run *chatRun, connID string, to chatapp.Address, text string, send func(context.Context, chatapp.App, chatapp.Address, string) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), chatSendLimit)
	defer cancel()
	err := send(ctx, run.app, to, text)
	if err != nil {
		slog.Warn("bots: an answer did not reach the chat", "connector", connID, "error", err)
	}
	return err
}

func (s *Service) showTyping(run *chatRun, ref string, to chatapp.Address) {
	ctx, cancel := context.WithTimeout(run.ctx, typingLongest)
	s.chats.mu.Lock()
	run.typing[ref] = cancel
	s.chats.mu.Unlock()
	s.chats.done.Go(func() {
		defer cancel()
		// A fast answer does not cut the call off, whose sign would then stay for good.
		during, set := context.WithTimeout(context.WithoutCancel(ctx), markLimit)
		undo, ok := chatapp.Mark(during, run.app, to)
		set()
		if ok {
			<-ctx.Done()
			after, done := context.WithTimeout(context.Background(), unmarkLimit)
			defer done()
			undo(after)
			return
		}
		tick := time.NewTicker(typingEvery)
		defer tick.Stop()
		for {
			if run.app.Typing(ctx, to) != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

func (s *Service) stopTyping(run *chatRun, ref string) {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	if cancel := run.typing[ref]; cancel != nil {
		cancel()
		delete(run.typing, ref)
	}
}
