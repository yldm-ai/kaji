//go:build !js

package bots

import (
	"cmp"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// groupChatLabel is the group of a chat service that a session answers, as the address of the chat, or the inbound connector whose event it takes up. The chat of one person counts as a group when the owner keeps that person to it. Workers that it starts have it too. Only the daemon sets it.
const groupChatLabel = "kaji.bot_group_chat"

var errOutsideGroup = errors.New("this work was asked for in a group, through a connector or by somebody whom the owner keeps to the chat, where the bot may work only in the project that its owner set for it, or in the bot's own folder when none is set; the owner can choose another project under Connectors, and under Who can ask let a person use all of them")

// GroupChat is the address of the group, or the inbound connector, that a session works for, empty when it works for neither.
func GroupChat(a protocol.SessionSnapshot) string { return a.Labels[groupChatLabel] }

// InFolder reports whether path is dir or something in it, after following the links of both. A path that is not there is not in it.
func InFolder(path, dir string) bool {
	if !filepath.IsAbs(path) || !filepath.IsAbs(dir) {
		return false
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// keepInGroup holds a worker to what the owner set for the group that asks for it, and returns the group, or nothing for work that no group asks for. What remains in req is the owner's choice, so that no path of the model is followed later.
func (s *Service) keepInGroup(req *protocol.BotWorkerSpawnRequest, b protocol.Bot) (string, error) {
	if req.CallerSessionID == "" {
		return "", nil
	}
	caller, _ := s.deps.Sessions.Get(req.CallerSessionID)
	group := GroupChat(caller)
	if group == "" {
		return "", nil
	}
	// Another bot can have a wider access mode.
	if caller.Labels["kaji.bot_id"] != b.ID {
		return "", errors.New("the bot of a group can start workers only for itself")
	}
	set, err := s.chatSetup(group, caller.Labels[eventRepositoryLabel], b)
	if err != nil {
		return "", err
	}
	project, cwd := strings.TrimSpace(req.ProjectID), strings.TrimSpace(req.Cwd)
	if project != "" && project != set.project.ID || cwd != "" && !InFolder(cwd, set.dir) {
		if set.open {
			if err := s.askForGroup(b.ID, group); err != nil {
				slog.Warn("bots: the owner could not be asked for the project of a group", "chat", group, "error", err)
			}
		}
		return "", errOutsideGroup
	}
	req.ProjectID, req.Cwd = set.project.ID, ""
	return group, nil
}

// askForGroup tells the owner that somebody in a group asked for work in a project and none is chosen for it. The events of a connector are told of when they come in.
func (s *Service) askForGroup(botID, address string) error {
	connID, _, _ := strings.Cut(address, ":")
	conn, _, ok, err := s.deps.Store.GetBotConnector(connID)
	if err != nil || !ok || conn.Kind.Inbound() {
		return err
	}
	c, _, err := s.deps.Store.GetBotChat(address)
	if err != nil {
		return err
	}
	service := connectorService(conn.Kind)
	if conn.Kind == protocol.BotConnectorPlugin {
		service = cmp.Or(conn.AccountLabel, service)
	}
	return s.askForProject(botID, address, strings.TrimSpace(service+" "+cmp.Or(c.Place, c.Person)))
}
