//go:build !js

package bots

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatSetupLabel is the mark of the settings that a session of a chat began with. It is missing when nothing was set.
	chatSetupLabel = "kaji.bot_chat_setup"
	// chatProjectLabel is the project of a session of a chat.
	chatProjectLabel = "kaji.bot_chat_project"
	// chatProjectFiles is the folder of a project with the files of its chats. It lies in the one for attachments, which stays out of git.
	chatProjectFiles = protocol.AttachmentUploadDir + "/chat"
	// eventRepositoryLabel is the address of the repository whose GitHub event a session takes up, and of the workers it starts. Without a choice of the owner it decides the project.
	eventRepositoryLabel = "kaji.bot_event_repository"
)

// inboundEvent is what an inbound connector gave to a bot.
type inboundEvent struct {
	connector string
	// repository is its address when the event is of one.
	repository string
	// source names the service and the place there for the owner.
	source string
}

// chatSetup is what the owner set for a chat: the folder in which the bot answers there, its project, and instructions.
type chatSetup struct {
	dir, prompt, mark string
	project           protocol.Project
	// open is set when the bot works in its own folder and the owner did not choose that.
	open bool
}

// chatSetup reads the settings of a chat. A topic of a group without its own has those of the group. The events of repository, for which the owner chose nothing, belong to the project that has it.
func (s *Service) chatSetup(address, repository string, b protocol.Bot) (chatSetup, error) {
	set := chatSetup{dir: b.Dir}
	c, _, err := s.deps.Store.GetBotChat(address)
	if err != nil {
		return set, err
	}
	if group := groupOf(address); c.ProjectID == "" && c.Prompt == "" && group != address {
		if c, _, err = s.deps.Store.GetBotChat(group); err != nil {
			return set, err
		}
	}
	set.prompt = c.Prompt
	if c.ProjectID != "" {
		// Without its project, which was removed from Kaji, the chat is one of the bot alone.
		p, found, err := s.deps.Store.GetProject(c.ProjectID)
		if err != nil {
			return set, err
		}
		if found {
			set.dir, set.project = p.Path, p
		}
	}
	set.open = set.project.ID == "" && c.ProjectID != protocol.BotOwnFolder
	if set.open && repository != "" {
		p, err := s.projectOf(repository)
		if err != nil {
			return set, err
		}
		if p.ID != "" {
			set.dir, set.project, set.open = p.Path, p, false
		}
	}
	if set.project.ID != "" || set.prompt != "" {
		sum := sha256.Sum256([]byte(set.dir + "\x00" + set.prompt))
		set.mark = hex.EncodeToString(sum[:8])
	}
	return set, nil
}

// projectOf is the only project whose remote is repository, and none when there are several.
func (s *Service) projectOf(repository string) (protocol.Project, error) {
	list, err := s.deps.Store.ListProjects()
	if err != nil {
		return protocol.Project{}, err
	}
	var found protocol.Project
	for _, p := range list {
		if !gitremote.Same(p.RemoteURL, repository) {
			continue
		}
		if found.ID != "" {
			return protocol.Project{}, nil
		}
		found = p
	}
	return found, nil
}

// askForProject tells the owner once that the bot stays in its own folder for a connector or a group because no project is chosen. address is that of the settings, and source names it. A bot tells of one at a time, and of the next one when something comes from there again.
func (s *Service) askForProject(botID, address, source string) error {
	connID, _, _ := strings.Cut(address, ":")
	chats, err := s.deps.Store.ListBotChats(connID, -1)
	if err != nil {
		return err
	}
	known := false
	for _, c := range chats {
		known = known || c.Address == address
		// The topics of a group are asked for together.
		if c.ProjectAsked && groupOf(c.Address) == groupOf(address) {
			return nil
		}
	}
	if !known {
		if err := s.deps.Store.SaveBotChat(store.BotChat{Address: address, ConnectorID: connID, At: time.Now()}); err != nil {
			return err
		}
	}
	asks := false
	b, err := s.updateBot(botID, func(b *protocol.Bot) {
		if asks = b.Held.Address == ""; asks {
			b.Held = protocol.BotHeldWork{Address: address, Source: source, At: time.Now().UTC()}
		}
	})
	if err != nil || !asks {
		return err
	}
	s.emitBot(&b, b.ID, false)
	return s.deps.Store.UpdateBotChat(address, func(set *store.BotChatSettings) { set.ProjectAsked = true })
}

// groupOf is the address of a chat without its topic.
func groupOf(address string) string {
	if parts := strings.Split(address, ":"); len(parts) == 3 {
		return parts[0] + ":" + parts[1]
	}
	return address
}

// SettleHeld ends what askForProject told of address, of a topic in this chat, or of a chat of this connector.
func (s *Service) SettleHeld(botID, address string) error {
	settled := false
	b, err := s.updateBot(botID, func(b *protocol.Bot) {
		if settled = address != "" && (b.Held.Address == address || strings.HasPrefix(b.Held.Address, address+":")); settled {
			b.Held = protocol.BotHeldWork{}
		}
	})
	if err == nil && settled {
		s.emitBot(&b, b.ID, false)
	}
	return err
}

func (c chatSetup) folder() string {
	if c.project.ID == "" {
		return ""
	}
	return chatProjectFiles
}

func (c chatSetup) label(labels map[string]string) {
	if c.mark != "" {
		labels[chatSetupLabel] = c.mark
	}
	if c.project.ID != "" {
		labels[chatProjectLabel] = c.project.ID
	}
}

func (c chatSetup) instructions() string {
	var b strings.Builder
	if p := c.project; p.ID != "" {
		fmt.Fprintf(&b, "\n\n## Project of this chat\nThis chat is about the project %q, and your working directory is its folder. For a change of its files use bot_spawn_worker with projectId %q.", cmp.Or(p.Name, p.ID), p.ID)
	}
	if c.prompt != "" {
		b.WriteString("\n\n## Instructions of your owner for this chat\n" + c.prompt)
	}
	return b.String()
}

// chatFolder is the part of a session's working directory with the files of its chat.
func chatFolder(a protocol.SessionSnapshot) string {
	if a.Labels[chatProjectLabel] == "" {
		return ""
	}
	return chatProjectFiles
}

// secretsOf is the workspace whose saved secrets are masked in what a session sends to a chat. One that answers for a project is in no workspace, so it gets none of the secrets, but it can find them in the files.
func (s *Service) secretsOf(a protocol.SessionSnapshot) string {
	project := a.Labels[chatProjectLabel]
	if a.WorkspaceID != "" || project == "" {
		return a.WorkspaceID
	}
	list, err := s.deps.Store.ListWorkspaces(true)
	if err != nil {
		return ""
	}
	id := ""
	for _, ws := range list {
		if ws.ProjectID != project {
			continue
		}
		if ws.Cwd == a.Cwd {
			return ws.ID
		}
		id = ws.ID
	}
	return id
}

// ignoreChatFiles keeps the folder for attachments of a project out of git, as an upload does.
func ignoreChatFiles(project *os.Root) error {
	f, err := project.OpenFile(path.Join(protocol.AttachmentUploadDir, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("*\n")
	return errors.Join(err, f.Close())
}

// chatToSet is the chat at address, or an inbound connector, which has settings and no chat to write to.
func (s *Service) chatToSet(address string) (store.BotChat, error) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(address)
	if err != nil {
		return store.BotChat{}, err
	}
	if ok && conn.Kind.Inbound() {
		return store.BotChat{Address: conn.ID, ConnectorID: conn.ID, Place: cmp.Or(conn.ChannelOrRepo, string(conn.Kind))}, nil
	}
	return s.chatToWrite(address)
}

// withProject adds what the owner set for an inbound connector, and the project that counts without a choice.
func (s *Service) withProject(conn *protocol.BotConnector) error {
	if !conn.Kind.Inbound() {
		return nil
	}
	c, _, err := s.deps.Store.GetBotChat(conn.ID)
	if err != nil {
		return err
	}
	conn.ProjectID, conn.Prompt = c.ProjectID, c.Prompt
	if repo := strings.TrimSpace(conn.ChannelOrRepo); conn.Kind == protocol.BotConnectorGitHub && repo != "" {
		p, err := s.projectOf(gitHubAddress(repo))
		if err != nil {
			return err
		}
		conn.DefaultProjectID = p.ID
	}
	return nil
}

// SetChat replaces the project and the instructions of a chat or of an inbound connector. Its conversation begins anew with the next message.
func (s *Service) SetChat(req protocol.BotChatSetRequest) (protocol.BotChat, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if utf8.RuneCountInString(prompt) > protocol.MaxBotChatPrompt {
		return protocol.BotChat{}, fmt.Errorf("the instructions of a chat may have %d characters", protocol.MaxBotChatPrompt)
	}
	if req.ProjectID != "" && req.ProjectID != protocol.BotOwnFolder {
		p, ok, err := s.deps.Store.GetProject(req.ProjectID)
		if err != nil {
			return protocol.BotChat{}, err
		}
		if !ok {
			return protocol.BotChat{}, fmt.Errorf("project %q not found", req.ProjectID)
		}
		if info, err := os.Stat(p.Path); err != nil || !info.IsDir() {
			return protocol.BotChat{}, fmt.Errorf("the folder of %s is not there", cmp.Or(p.Name, p.ID))
		}
	}
	c, err := s.chatToSet(req.Address)
	if err != nil {
		return protocol.BotChat{}, err
	}
	if req.ProjectID == protocol.BotOwnFolder && c.Address != c.ConnectorID {
		return protocol.BotChat{}, errors.New("a chat without a project is in the bot's own folder already")
	}
	// The chat of a plugin is known before anybody wrote there.
	if _, known, err := s.deps.Store.GetBotChat(c.Address); err != nil {
		return protocol.BotChat{}, err
	} else if !known {
		c.At = time.Now()
		if err := s.deps.Store.SaveBotChat(c); err != nil {
			return protocol.BotChat{}, err
		}
	}
	if err := s.deps.Store.UpdateBotChat(c.Address, func(set *store.BotChatSettings) {
		if req.ProjectID != "" && req.ProjectID != set.ProjectID {
			// Should this project go, the owner hears of it again.
			set.ProjectAsked = false
		}
		set.ProjectID, set.Prompt = req.ProjectID, prompt
		c.BotChatSettings = *set
	}); err != nil {
		return protocol.BotChat{}, err
	}
	conn, _, ok, err := s.deps.Store.GetBotConnector(c.ConnectorID)
	if err != nil || !ok {
		return protocol.BotChat{}, cmp.Or(err, errChatGone)
	}
	if req.ProjectID != "" {
		if err := s.SettleHeld(conn.BotID, c.Address); err != nil {
			return protocol.BotChat{}, err
		}
	}
	b, err := s.GetBot(conn.BotID)
	if err != nil {
		return protocol.BotChat{}, err
	}
	s.emitBot(&b, b.ID, false)
	return shownChat(b, conn, c), nil
}
