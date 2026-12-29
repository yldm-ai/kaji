//go:build !js

package bots

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatsPerConnector is how many chats a connector lists, the ones with the newest message.
	chatsPerConnector = 100
	// chatSeenAgain is how old the note of a chat gets before another message renews it.
	chatSeenAgain = 24 * time.Hour
)

var errChatGone = errors.New("the bot cannot write to this chat: nobody who may ask it has written there")

// chatHome is the chat of a message as a place to write to later. A topic that holds only answers, or whose name comes from a plugin, is left out.
func chatHome(kind protocol.BotConnectorKind, a chatapp.Address) chatapp.Address {
	a.Message = ""
	switch kind {
	case protocol.BotConnectorFeishu, protocol.BotConnectorLark, protocol.BotConnectorPlugin:
		a.Thread = ""
	}
	return a
}

func chatAddress(connID string, a chatapp.Address) string {
	address := connID + ":" + chatPart.Replace(a.Chat)
	if a.Thread != "" {
		address += ":" + chatPart.Replace(a.Thread)
	}
	return address
}

// rememberChat notes a chat in which somebody who may ask wrote, so that the bot can write there first.
func (s *Service) rememberChat(conn protocol.BotConnector, m chatapp.Message, who chatapp.Person) {
	home := chatHome(conn.Kind, m.Address)
	c := store.BotChat{
		Address: chatAddress(conn.ID, home), ConnectorID: conn.ID, Chat: home.Chat, Thread: home.Thread,
		PersonID: who.ID, Username: who.Username, Person: outsideName(m.From.Name), Place: outsideName(m.Place), At: time.Now(),
	}
	old, known, err := s.deps.Store.GetBotChat(c.Address)
	if err == nil && known && c.At.Sub(old.At) < chatSeenAgain && old.Place == c.Place {
		// In a group the note keeps its person while that one may ask, so that it is not written anew with each message.
		same := old.PersonID == c.PersonID && old.Username == c.Username && old.Person == c.Person
		if allowed, err := s.mayWriteFirst(conn, old); err == nil && allowed && (same || c.Place != "") {
			return
		}
	}
	if err == nil {
		err = s.deps.Store.SaveBotChat(c)
	}
	if err != nil {
		slog.Warn("bots: a chat could not be noted", "connector", conn.ID, "error", err)
	}
}

// mayWriteFirst reports whether the person who wrote in a chat may still ask, and the connector still reads it.
func (s *Service) mayWriteFirst(conn protocol.BotConnector, c store.BotChat) (bool, error) {
	if !conn.Enabled || !conn.Kind.ChatService() || conn.ChannelOrRepo != "" && conn.ChannelOrRepo != c.Chat {
		return false, nil
	}
	who := chatapp.Person{ID: c.PersonID, Username: c.Username}
	if conn.Kind == protocol.BotConnectorPlugin {
		who = chatapp.Person{ID: protocol.PluginChatPrincipal(conn.AppID, c.Chat)}
	}
	return s.chatCallerAllowed(conn, who)
}

// ListChats returns the chats that a bot may write to without being asked, or those of every bot when idOrHandle is empty.
func (s *Service) ListChats(idOrHandle string) ([]protocol.BotChat, error) {
	var list []protocol.Bot
	if strings.TrimSpace(idOrHandle) == "" {
		all, err := s.deps.Store.ListBots()
		if err != nil {
			return nil, err
		}
		list = all
	} else {
		b, err := s.GetBot(idOrHandle)
		if err != nil {
			return nil, err
		}
		list = []protocol.Bot{b}
	}
	out := []protocol.BotChat{}
	for _, b := range list {
		conns, err := s.ListConnectors(b.ID)
		if err != nil {
			return nil, err
		}
		for _, conn := range conns {
			chats, err := s.connectorChats(conn)
			if err != nil {
				return nil, err
			}
			for _, c := range chats {
				allowed, err := s.mayWriteFirst(conn, c)
				if err != nil {
					return nil, err
				}
				if !allowed {
					continue
				}
				out = append(out, shownChat(b, conn, c))
			}
		}
	}
	return out, nil
}

func shownChat(b protocol.Bot, conn protocol.BotConnector, c store.BotChat) protocol.BotChat {
	return protocol.BotChat{
		Address: c.Address, BotID: b.ID, BotName: b.Name, Kind: conn.Kind, AccountLabel: conn.AccountLabel,
		Name: cmp.Or(c.Place, c.Person, c.Username, c.Chat), Group: c.Place != "", Problem: conn.Problem,
		ProjectID: c.ProjectID, Prompt: c.Prompt,
	}
}

// connectorChats are the chats a connector knows. A plugin's chat is known once it is allowed, since Who Can Ask names it.
func (s *Service) connectorChats(conn protocol.BotConnector) ([]store.BotChat, error) {
	if !conn.Enabled || !conn.Kind.ChatService() {
		return nil, nil
	}
	chats, err := s.deps.Store.ListBotChats(conn.ID, chatsPerConnector)
	if err != nil || conn.Kind != protocol.BotConnectorPlugin {
		return chats, err
	}
	rules, err := s.ListAccessRules(conn.BotID)
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		c, ok := chatOfRule(conn, r)
		if ok && !slices.ContainsFunc(chats, func(known store.BotChat) bool { return known.Address == c.Address }) {
			chats = append(chats, c)
		}
	}
	return chats, nil
}

func chatOfRule(conn protocol.BotConnector, r protocol.BotAccessRule) (store.BotChat, bool) {
	if r.Source != protocol.BotConnectorPlugin {
		return store.BotChat{}, false
	}
	plugin, chat, ok := protocol.CutPluginChat(strings.TrimSpace(r.Principal))
	if !ok || plugin != conn.AppID {
		return store.BotChat{}, false
	}
	name := ""
	if r.DisplayName != r.Principal {
		name = outsideName(r.DisplayName)
	}
	return store.BotChat{Address: chatAddress(conn.ID, chatapp.Address{Chat: chat}), ConnectorID: conn.ID, Chat: chat, Person: name}, true
}

// chatToWrite finds the chat of an address, and checks once more that the bot may write there.
func (s *Service) chatToWrite(address string) (store.BotChat, error) {
	connID, _, _ := strings.Cut(address, ":")
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil {
		return store.BotChat{}, err
	}
	if !ok {
		return store.BotChat{}, errChatGone
	}
	chats, err := s.connectorChats(conn)
	if err != nil {
		return store.BotChat{}, err
	}
	i := slices.IndexFunc(chats, func(c store.BotChat) bool { return c.Address == address })
	if i < 0 {
		c, known, err := s.deps.Store.GetBotChat(address)
		if err != nil {
			return store.BotChat{}, err
		}
		if !known {
			return store.BotChat{}, errChatGone
		}
		chats, i = []store.BotChat{c}, 0
	}
	allowed, err := s.mayWriteFirst(conn, chats[i])
	if err != nil {
		return store.BotChat{}, err
	}
	if !allowed {
		return store.BotChat{}, errChatGone
	}
	return chats[i], nil
}

// CheckChat reports whether a bot may write to the chat of an address.
func (s *Service) CheckChat(address string) error {
	_, err := s.chatToWrite(address)
	return err
}

// WriteChat writes to a chat that did not ask, for whoever owns the bot.
func (s *Service) WriteChat(ctx context.Context, req protocol.BotChatSendRequest) error {
	size := 0
	files := make([]chatapp.Upload, 0, len(req.Files))
	for _, f := range req.Files {
		name := filepath.Base(filepath.ToSlash(f.Name))
		switch size += len(f.Data); {
		case size > protocol.MaxBotChatFileBytes:
			return fmt.Errorf("the files hold more than %s", protocol.FormatBytes(protocol.MaxBotChatFileBytes))
		case len(f.Data) == 0:
			return fmt.Errorf("%s is empty", name)
		case s.holdsSecret("", f.Data):
			return fmt.Errorf("%s holds a saved secret", name)
		}
		files = append(files, chatapp.Upload{Name: name, Data: maskedFile(f.Data)})
	}
	if len(files) > chatFiles {
		return fmt.Errorf("a message has at most %d files", chatFiles)
	}
	return s.writeChat(ctx, req.Address, "", req.Text, files)
}

// DeliverRun writes what a scheduled run answered to a chat, with the files that the answer links in the outbox.
func (s *Service) DeliverRun(ctx context.Context, address string, run protocol.SessionSnapshot, answer string) error {
	text, names := chatUploads(run.Cwd, chatFolder(run), protocol.WithoutSilentParts(answer))
	if text == "" && len(names) == 0 {
		// The run chose to stay silent.
		return nil
	}
	var files []chatapp.Upload
	var missing []error
	for i, name := range names {
		if i == chatFiles {
			missing = append(missing, fmt.Errorf("only the first %d files were sent", chatFiles))
			break
		}
		file, err := s.readUpload(run, name)
		if err != nil {
			missing = append(missing, fmt.Errorf("%s: %w", filepath.Base(name), err))
			continue
		}
		files = append(files, file)
	}
	if text != "" || len(files) > 0 {
		missing = append(missing, s.writeChat(ctx, address, run.WorkspaceID, text, files))
	}
	return errors.Join(missing...)
}

func (s *Service) writeChat(ctx context.Context, address, workspaceID, text string, files []chatapp.Upload) error {
	if text = strings.TrimSpace(text); text == "" && len(files) == 0 {
		return errors.New("there is nothing to send")
	}
	c, err := s.chatToWrite(address)
	if err != nil {
		return err
	}
	s.chats.mu.Lock()
	run := s.chats.runs[c.ConnectorID]
	s.chats.mu.Unlock()
	if run == nil {
		return errors.New("the bot is not connected to this chat service now")
	}
	if s.deps.Admit != nil && !s.deps.Admit("chat:"+address) {
		return errors.New("too many messages to this chat at once")
	}
	if s.deps.RedactOutput != nil {
		text = s.deps.RedactOutput(workspaceID, text)
	}
	text = protocol.MaskKeys(text)
	to := chatapp.Address{Chat: c.Chat, Thread: c.Thread}
	ctx, cancel := context.WithTimeout(ctx, chatSendLimit)
	defer cancel()
	if text != "" {
		if err := chatapp.SendAnswer(ctx, run.app, to, text); err != nil {
			return err
		}
	}
	var failed []error
	for _, f := range files {
		if err := run.app.SendFile(ctx, to, f); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", f.Name, err))
		}
	}
	if len(failed) > 0 && (text != "" || len(failed) < len(files)) {
		return fmt.Errorf("the rest of the message arrived, so sending it again repeats that: %w", errors.Join(failed...))
	}
	return errors.Join(failed...)
}

// holdsSecret reports whether a text file holds a saved secret. An answer in words has it masked.
func (s *Service) holdsSecret(workspaceID string, data []byte) bool {
	if s.deps.RedactOutput == nil || !utf8.Valid(data) {
		return false
	}
	text := string(data)
	return s.deps.RedactOutput(workspaceID, text) != text
}

// maskedFile masks the access keys in a text file, as in an answer. What a document or an archive packs is not looked into.
func maskedFile(data []byte) []byte {
	if !utf8.Valid(data) {
		return data
	}
	text := string(data)
	if masked := protocol.MaskKeys(text); masked != text {
		return []byte(masked)
	}
	return data
}
