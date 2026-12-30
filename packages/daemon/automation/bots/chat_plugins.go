//go:build !js

package bots

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (s *Service) pluginChats(pluginID string) (app chatapp.App, name, problem string, err error) {
	if s.deps.PluginChats == nil {
		return nil, "", protocol.BotConnectorProblemPluginGone, nil
	}
	return s.deps.PluginChats(pluginID)
}

// checkPluginConnector completes a connector that is saved. Only a plugin that is there and brings chats can be switched on; it may be off itself.
func (s *Service) checkPluginConnector(conn *protocol.BotConnector) error {
	conn.SigningSecret, conn.WebhookKeyHint = "", ""
	if conn.AppID = strings.TrimSpace(conn.AppID); conn.AppID == "" {
		saved, _, _, err := s.deps.Store.GetBotConnector(conn.ID)
		if err != nil {
			return err
		}
		if conn.AppID = saved.AppID; conn.AppID == "" {
			return errors.New("a plugin connector needs the ID of a plugin")
		}
	}
	_, name, problem, err := s.pluginChats(conn.AppID)
	if err != nil {
		return err
	}
	if name != "" {
		conn.AccountLabel = outsideName(name)
	}
	if conn.Enabled {
		switch problem {
		case protocol.BotConnectorProblemPluginGone:
			return fmt.Errorf("plugin %q is not installed", conn.AppID)
		case protocol.BotConnectorProblemPluginChats:
			return fmt.Errorf("plugin %q brings no chat messages", conn.AppID)
		}
	}
	return nil
}

// PluginsChanged connects the bots to the plugins that bring chat messages now, and disconnects them from the others. A plugin that was removed has its connectors switched off, so that whatever is installed under its ID later receives nothing until the user switches them on again.
func (s *Service) PluginsChanged() {
	news := s.checkPlugins()
	s.syncChats()
	for _, id := range news {
		s.chatChanged(id)
	}
}

// checkPlugins returns the connectors whose plugin came, went or changed its state.
func (s *Service) checkPlugins() []string {
	if s.deps.PluginChats == nil {
		return nil
	}
	list, err := s.deps.Store.ListBots()
	if err != nil {
		return nil
	}
	var news []string
	for _, b := range list {
		conns, err := s.deps.Store.ListBotConnectors(b.ID)
		if err != nil {
			return news
		}
		for _, c := range conns {
			if c.Kind != protocol.BotConnectorPlugin {
				continue
			}
			_, _, problem, err := s.pluginChats(c.AppID)
			if err != nil {
				return news
			}
			if problem == protocol.BotConnectorProblemPluginGone && c.Enabled {
				if _, err := s.deps.Store.UpdateBotConnector(c.ID, func(now *protocol.BotConnector) bool {
					off := now.Enabled && now.Kind == c.Kind && now.AppID == c.AppID
					now.Enabled = now.Enabled && !off
					return off
				}); err != nil {
					slog.Warn("bots: the connector of a removed plugin could not be switched off", "connector", c.ID, "error", err)
				}
			}
			s.chats.mu.Lock()
			known, ok := s.chats.plugins[c.ID]
			s.chats.plugins[c.ID] = problem
			s.chats.mu.Unlock()
			if ok && known != problem || !ok && problem != "" {
				news = append(news, c.ID)
			}
		}
	}
	return news
}
