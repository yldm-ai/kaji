//go:build !js

package mcp

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
)

// groupChatTools are the tools of a session that works for a group of a chat service, or for a person whom the owner keeps to the chat, besides those of the browser. They act on its own conversation, its own bot or its own folder. Every other tool is refused, also one that is added later, because these people may not reach the other projects, sessions and automations of the owner.
//
// Note: why each kind is in or out, see .agents/notes/implemented/feature/2026-12-28-a-group-stays-in-its-project.md.
var groupChatTools = map[string]bool{
	"report_progress": true, "render_visual": true, "make_picture": true, "canvas_look": true, "canvas_draw": true,
	"list_models": true, "list_providers": true, "inspect_provider": true, "get_current_workspace": true,
	// The parent of a worker is a session of the same group, and a session answers only its own workers.
	"ask_parent": true, "reply": true,

	"bot_spawn_worker": true, "bot_read_memory": true, "bot_write_memory": true, "bot_list_items": true,
	"bot_create_item": true, "bot_update_item": true, "bot_ask_owner": true, "bot_suggest": true,

	"git_status": true, "ci_logs": true, "comment_on_issue": true, "set_issue_state": true,
	"pull_request_read": true, "pull_request_create": true, "pull_request_update": true, "pull_request_respond": true,
	"pull_request_review": true, "pull_request_merge": true,
}

var (
	errGroupTool   = errors.New("this work was asked for in a group, through a connector or by somebody whom the owner keeps to the chat, which may not use this tool: it reaches beyond the project set there")
	errGroupTarget = errors.New("this work was asked for in a group, through a connector or by somebody whom the owner keeps to the chat, so this tool works only with the bot itself, its own workspace and its own folder")
)

// keepInGroup refuses a call with which a session that works for a group would reach beyond what the owner set for the chat.
func (c *catalog) keepInGroup(tool string, args any) error {
	if c.owner == nil {
		return nil
	}
	snap, ok := c.owner.sessions.Get(c.caller)
	if !ok || bots.GroupChat(snap) == "" {
		return nil
	}
	if !groupChatTools[tool] && !strings.HasPrefix(tool, "browser_") {
		return errGroupTool
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	var in struct {
		BotID       string `json:"botId"`
		GroupID     string `json:"groupId"`
		WorkspaceID string `json:"workspaceId"`
		Cwd         string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	if id := strings.TrimSpace(in.BotID); id != "" && id != snap.Labels["kaji.bot_id"] {
		b, err := c.owner.deps.Bots.GetBot(id)
		if err != nil || b.ID != snap.Labels["kaji.bot_id"] {
			return errGroupTarget
		}
	}
	if strings.TrimSpace(in.GroupID) != "" || in.WorkspaceID != "" && in.WorkspaceID != snap.WorkspaceID {
		return errGroupTarget
	}
	// The folder of a worker is compared with the project of the chat where it starts.
	if cwd := strings.TrimSpace(in.Cwd); cwd != "" && tool != "bot_spawn_worker" && !bots.InFolder(cwd, snap.Cwd) {
		return errGroupTarget
	}
	return nil
}
