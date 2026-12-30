//go:build !js

package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatQueueLimit is how many messages of a plugin wait for one bot, and chatQueuePerChat how many of them one chat may have. More are refused, so a flood in one chat neither fills the memory nor keeps the others out.
	chatQueueLimit   = 64
	chatQueuePerChat = 8
	chatIDLimit      = 256
	chatTextLimit    = 64 << 10
	chatServiceLimit = 40
	// chatRestart is how long an answer waits for a plugin that starts or reloads.
	chatRestart = 20 * time.Second
)

// chatMessage is what a "chat.message" of a plugin process brings. Everything in it was chosen by people outside or by the plugin.
type chatMessage struct {
	Chat struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"chat"`
	// Group marks a chat of several people. The plugin leaves out what is not meant for the bot there.
	Group  bool   `json:"group"`
	Thread string `json:"thread"`
	ID     string `json:"id"`
	From   struct {
		Name string `json:"name"`
	} `json:"from"`
	Text  string     `json:"text"`
	Files []chatFile `json:"files"`
}

// chatFile is a file that the plugin saved in its data directory at Path, or that it saves there once Kaji asks for Ref.
type chatFile struct {
	Path     string `json:"path"`
	Ref      string `json:"ref"`
	Size     int64  `json:"size"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Voice    bool   `json:"voice"`
	Text     string `json:"text"`
}

func checkChat(p protocol.PluginManifest) error {
	if p.Chat == nil {
		return nil
	}
	name := strings.TrimSpace(p.Chat.Service)
	if name == "" || utf8.RuneCountInString(name) > chatServiceLimit || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return fmt.Errorf("chat.service must name the chat service in at most %d characters", chatServiceLimit)
	}
	if p.Server == nil || len(p.Server.Command) == 0 {
		return errors.New("chat needs a server.command that brings the messages")
	}
	p.Chat.Service = name
	if p.Chat.MaxFileSize < 0 {
		return errors.New("chat.maxFileSize must not be negative")
	}
	for _, kind := range p.Chat.FileTypes {
		if !validFileType(kind) {
			return fmt.Errorf("chat.fileTypes holds %q, which is neither a type as image/png nor a family as image/*", kind)
		}
	}
	return nil
}

func validFileType(kind string) bool {
	family, one, ok := strings.Cut(kind, "/")
	if !ok || family == "*" {
		return false
	}
	if one == "*" {
		kind = family + "/x"
	}
	_, params, err := mime.ParseMediaType(kind)
	return err == nil && len(params) == 0
}

// takesFile reports whether the chat service takes a file of this size and type. A plugin that names no types takes all.
func takesFile(chat protocol.PluginChat, size int, mimeType string) error {
	if chat.MaxFileSize > 0 && int64(size) > chat.MaxFileSize {
		return chatapp.ErrFileSize
	}
	if len(chat.FileTypes) == 0 {
		return nil
	}
	mimeType, _, _ = strings.Cut(mimeType, ";")
	family, _, _ := strings.Cut(mimeType, "/")
	for _, kind := range chat.FileTypes {
		if strings.EqualFold(kind, mimeType) {
			return nil
		}
		if len(kind) == len(family)+2 && kind[len(family)] == '/' && kind[len(family)+1] == '*' && strings.EqualFold(kind[:len(family)], family) {
			return nil
		}
	}
	return chatapp.ErrFileType
}

func validChatID(id string) bool {
	if id == "" || len(id) > chatIDLimit {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= utf8.RuneSelf {
			return utf8.ValidString(id) && !strings.ContainsFunc(id, func(r rune) bool { return r == ' ' || !unicode.IsPrint(r) })
		}
		if c <= ' ' || c == 0x7f {
			return false
		}
	}
	return true
}

func (m *Manager) chatMessageOf(pluginID string, raw json.RawMessage) (chatapp.Message, error) {
	var in chatMessage
	if err := json.Unmarshal(raw, &in); err != nil {
		return chatapp.Message{}, fmt.Errorf("invalid chat message: %w", err)
	}
	size := len(in.Text)
	for _, f := range in.Files {
		size += len(f.Text) + len(f.Ref)
	}
	switch {
	case !validChatID(in.Chat.ID):
		return chatapp.Message{}, errors.New("invalid chat message: chat.id is missing, too long or holds spaces")
	case !validChatID(in.ID):
		return chatapp.Message{}, errors.New("invalid chat message: id is missing, too long or holds spaces")
	case in.Thread != "" && !validChatID(in.Thread):
		return chatapp.Message{}, errors.New("invalid chat message: thread is too long or holds spaces")
	case size > chatTextLimit:
		return chatapp.Message{}, fmt.Errorf("the message is longer than %d bytes", chatTextLimit)
	}
	out := chatapp.Message{
		Address: chatapp.Address{Chat: in.Chat.ID, Thread: in.Thread, Message: in.ID},
		From:    chatapp.Person{ID: in.Chat.ID, Name: in.From.Name},
		Text:    strings.TrimSpace(in.Text),
	}
	if in.Group {
		if out.Place = in.Chat.Name; out.Place == "" {
			out.Place = "a group"
		}
	} else if out.From.Name == "" {
		out.From.Name = in.Chat.Name
	}
	for _, f := range in.Files {
		mimeType, _, err := mime.ParseMediaType(f.MimeType)
		if err != nil {
			mimeType = ""
		}
		out.Files = append(out.Files, chatapp.NewFile(f.Name, mimeType, f.Voice, strings.TrimSpace(f.Text), func(ctx context.Context) (io.ReadCloser, error) {
			if f.Size > chatapp.MaxFile {
				return nil, chatapp.ErrFileSize
			}
			path := f.Path
			if path == "" {
				var err error
				if path, err = (pluginChats{mgr: m, id: pluginID}).fetchFile(ctx, out.Address, f.Ref); err != nil {
					return nil, err
				}
			}
			return openChatFile(m.pluginDataDir(pluginID), path)
		}))
	}
	return out, nil
}

// openChatFile opens a file in the data directory of a plugin, and nothing outside it: a message must not be a way to have the bot read any file of this computer.
func openChatFile(dir, path string) (io.ReadCloser, error) {
	name := filepath.FromSlash(path)
	if filepath.IsAbs(name) {
		rel, err := filepath.Rel(dir, name)
		if err != nil || !filepath.IsLocal(rel) {
			// The plugin may know its directory without the links on the way to it.
			whole, err := filepath.EvalSymlinks(dir)
			if err != nil {
				return nil, err
			}
			if rel, err = filepath.Rel(whole, name); err != nil {
				return nil, err
			}
		}
		name = rel
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a file")
	}
	return root.Open(name)
}

// chatQueues hold the messages of plugins until the bots take them.
type chatQueues struct {
	mu sync.Mutex
	// open are the waiting messages per plugin, one queue for each bot that reads its chats.
	open map[string]map[*chatQueue]struct{}
	// closed are the plugins that were switched off or removed. What their process still sends while it stops is refused.
	closed map[string]bool
}

type chatQueue struct {
	list []chatapp.Message
	// more holds a token while list may have messages.
	more chan struct{}
}

func (c *chatQueues) add(pluginID string) *chatQueue {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := &chatQueue{more: make(chan struct{}, 1)}
	if c.open == nil {
		c.open = map[string]map[*chatQueue]struct{}{}
	}
	if c.open[pluginID] == nil {
		c.open[pluginID] = map[*chatQueue]struct{}{}
	}
	c.open[pluginID][q] = struct{}{}
	return q
}

func (c *chatQueues) remove(pluginID string, q *chatQueue) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.open[pluginID], q)
	if len(c.open[pluginID]) == 0 {
		delete(c.open, pluginID)
	}
}

// close refuses what a plugin sends from now on, and drops what waits.
func (c *chatQueues) close(pluginID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed == nil {
		c.closed = map[string]bool{}
	}
	c.closed[pluginID] = true
	for q := range c.open[pluginID] {
		q.list = nil
	}
}

func (c *chatQueues) reopen(pluginID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.closed, pluginID)
}

func (c *chatQueues) push(pluginID string, m chatapp.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed[pluginID] {
		return errors.New("the plugin is switched off")
	}
	if len(c.open[pluginID]) == 0 {
		return errors.New("no bot reads the chats of this plugin")
	}
	taken := false
	for q := range c.open[pluginID] {
		same := 0
		for _, w := range q.list {
			if w.Chat == m.Chat {
				same++
			}
		}
		if len(q.list) >= chatQueueLimit || same >= chatQueuePerChat {
			continue
		}
		taken = true
		q.list = append(q.list, m)
		select {
		case q.more <- struct{}{}:
		default:
		}
	}
	if !taken {
		return errors.New("too many messages wait already")
	}
	return nil
}

func (c *chatQueues) next(ctx context.Context, q *chatQueue) (chatapp.Message, bool) {
	for {
		c.mu.Lock()
		if len(q.list) > 0 && ctx.Err() == nil {
			m := q.list[0]
			q.list = q.list[1:]
			c.mu.Unlock()
			return m, true
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return chatapp.Message{}, false
		case <-q.more:
		}
	}
}

func (p *pluginProcess) chatMessage(raw json.RawMessage) error {
	if !p.chats {
		return errors.New("the manifest of the plugin declares no chat")
	}
	p.mu.Lock()
	stopping := p.stopping
	p.mu.Unlock()
	if stopping {
		return errors.New("the plugin is stopping")
	}
	m, err := p.mgr.chatMessageOf(p.pluginID, raw)
	if err != nil {
		p.logs.add("kaji", err.Error())
		return err
	}
	return p.mgr.chats.push(p.pluginID, m)
}

// Chats connects the chat service of a plugin under the plugin's name. problem is one of the protocol.BotConnectorProblemPlugin values when that is not possible, and err means that nobody knows.
func (m *Manager) Chats(id string) (app chatapp.App, name, problem string, err error) {
	list, err := m.listPlugins()
	if err != nil {
		return nil, "", "", err
	}
	for _, p := range list {
		if p.ID != id {
			continue
		}
		switch {
		case p.Chat == nil:
			return nil, p.Name, protocol.BotConnectorProblemPluginChats, nil
		case !m.active(p):
			return nil, p.Name, protocol.BotConnectorProblemPluginOff, nil
		}
		return pluginChats{m, id, p.Name}, p.Name, "", nil
	}
	return nil, "", protocol.BotConnectorProblemPluginGone, nil
}

// pluginChats is the chat service of a plugin as the bots use it. It outlives the plugin's process, which may be restarted.
type pluginChats struct {
	mgr      *Manager
	id, name string
}

func (c pluginChats) Listen(ctx context.Context, ready func(chatapp.Account), got func(chatapp.Message)) error {
	q := c.mgr.chats.add(c.id)
	defer c.mgr.chats.remove(c.id, q)
	ready(chatapp.Account{Name: c.name})
	for {
		m, ok := c.mgr.chats.next(ctx, q)
		if !ok {
			return ctx.Err()
		}
		got(m)
	}
}

func (c pluginChats) Send(ctx context.Context, to chatapp.Address, text string) error {
	_, err := c.call(ctx, "chat.send", to, map[string]any{"text": text})
	return err
}

// fetchFile has the plugin save a file of a message that is going to be answered, and returns where.
func (c pluginChats) fetchFile(ctx context.Context, from chatapp.Address, ref string) (string, error) {
	if ref == "" {
		return "", errors.New("the file has neither a path nor a ref")
	}
	out, err := c.call(ctx, "chat.fetch_file", chatapp.Address{Chat: from.Chat, Thread: from.Thread}, map[string]any{"messageId": from.Message, "ref": ref})
	if err != nil {
		return "", err
	}
	var saved struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(out, &saved); err != nil || saved.Path == "" {
		return "", errors.New("the plugin did not say where the file is")
	}
	return saved.Path, nil
}

// SendFile lends the plugin a copy of the file until it answers.
func (c pluginChats) SendFile(ctx context.Context, to chatapp.Address, file chatapp.Upload) error {
	mimeType := file.MimeType()
	list, err := c.mgr.listPlugins()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(list, func(p protocol.PluginManifest) bool { return p.ID == c.id && p.Chat != nil }); i >= 0 {
		if err := takesFile(*list[i].Chat, len(file.Data), mimeType); err != nil {
			return err
		}
	}
	dir, err := os.MkdirTemp("", "kaji-chat-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	name := filepath.Base(file.Name)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, file.Data, 0o600); err != nil {
		return err
	}
	_, err = c.call(ctx, "chat.send_file", to, map[string]any{"path": path, "name": name, "mimeType": mimeType, "size": len(file.Data)})
	return err
}

func (c pluginChats) Typing(ctx context.Context, to chatapp.Address) error {
	if proc := c.mgr.process(c.id); proc != nil {
		return proc.sendContext(ctx, chatCall("chat.typing", to, nil))
	}
	return nil
}

func chatCall(kind string, to chatapp.Address, more map[string]any) map[string]any {
	msg := map[string]any{"type": kind, "chatId": to.Chat, "threadId": to.Thread, "replyTo": to.Message}
	for k, v := range more {
		msg[k] = v
	}
	return msg
}

func (c pluginChats) call(ctx context.Context, kind string, to chatapp.Address, more map[string]any) (json.RawMessage, error) {
	for since := time.Now(); ; {
		if proc := c.mgr.process(c.id); proc != nil {
			return proc.call(ctx, chatCall(kind, to, more))
		}
		if _, _, problem, err := c.mgr.Chats(c.id); err != nil || problem != "" || time.Since(since) > chatRestart {
			return nil, fmt.Errorf("plugin %q is not running", c.id)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
