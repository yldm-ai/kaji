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
)

// chatSetup is what the owner set for a chat: the folder in which the bot answers there, its project, and instructions.
type chatSetup struct {
	dir, prompt, mark string
	project           protocol.Project
}

// chatSetup reads the settings of a chat. A topic of a group without its own has those of the group.
func (s *Service) chatSetup(address string, b protocol.Bot) (chatSetup, error) {
	set := chatSetup{dir: b.Dir}
	c, _, err := s.deps.Store.GetBotChat(address)
	if err != nil {
		return set, err
	}
	if parts := strings.Split(address, ":"); c.ProjectID == "" && c.Prompt == "" && len(parts) == 3 {
		if c, _, err = s.deps.Store.GetBotChat(parts[0] + ":" + parts[1]); err != nil {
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
	if set.project.ID != "" || set.prompt != "" {
		sum := sha256.Sum256([]byte(set.dir + "\x00" + set.prompt))
		set.mark = hex.EncodeToString(sum[:8])
	}
	return set, nil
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

// withProject adds what the owner set for an inbound connector.
func (s *Service) withProject(conn *protocol.BotConnector) error {
	if !conn.Kind.Inbound() {
		return nil
	}
	c, _, err := s.deps.Store.GetBotChat(conn.ID)
	conn.ProjectID, conn.Prompt = c.ProjectID, c.Prompt
	return err
}

// SetChat replaces the project and the instructions of a chat or of an inbound connector. Its conversation begins anew with the next message.
func (s *Service) SetChat(req protocol.BotChatSetRequest) (protocol.BotChat, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if utf8.RuneCountInString(prompt) > protocol.MaxBotChatPrompt {
		return protocol.BotChat{}, fmt.Errorf("the instructions of a chat may have %d characters", protocol.MaxBotChatPrompt)
	}
	if req.ProjectID != "" {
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
		set.ProjectID, set.Prompt = req.ProjectID, prompt
		c.BotChatSettings = *set
	}); err != nil {
		return protocol.BotChat{}, err
	}
	conn, _, ok, err := s.deps.Store.GetBotConnector(c.ConnectorID)
	if err != nil || !ok {
		return protocol.BotChat{}, cmp.Or(err, errChatGone)
	}
	b, err := s.GetBot(conn.BotID)
	if err != nil {
		return protocol.BotChat{}, err
	}
	s.emitBot(&b, b.ID, false)
	return shownChat(b, conn, c), nil
}
