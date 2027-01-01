//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxToolHooks bounds how many commands one tool call may start.
const maxToolHooks = 50

// toolHooks are the owner's commands around the tools of a turn that starts now.
func (d *Daemon) toolHooks() providers.ToolHooks {
	hooks := d.cfgMgr.Config().ToolHooks
	if len(hooks) == 0 {
		return providers.ToolHooks{}
	}
	return providers.ToolHooks{Hooks: hooks, CLI: d.hookCLI(), Dir: filepath.Join(d.cfgMgr.HomeDir(), "run", "tool-hooks")}
}

// handleToolHooksRPC serves tool_hooks.list, tool_hooks.save and tool_hooks.delete. The commands run as the owner around the work of every session, so the permission table admits only who may manage the access to this host, and no other request changes them.
func (d *Daemon) handleToolHooksRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgToolHooksListReq:
		d.sendSessionReply(client, protocol.MsgToolHooksListResp, sm.RequestID, protocol.ToolHooksResponse{Hooks: d.cfgMgr.Config().ToolHooks}, nil)
	case protocol.MsgToolHooksSaveReq:
		var req protocol.ToolHookSaveRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.saveToolHook(req.Hook)
		}
		d.recordAccess(client.actor(), protocol.AccessLogEntry{
			Action:  protocol.AccessChanged,
			Target:  req.Hook.ID,
			Subject: joinSubject("tool hook", req.Hook.Command),
		})(err)
		d.sendSessionReply(client, protocol.MsgToolHooksSaveResp, sm.RequestID, protocol.ToolHooksResponse{Hooks: d.cfgMgr.Config().ToolHooks}, err)
	case protocol.MsgToolHooksDeleteReq:
		var req protocol.ToolHookDeleteRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			_, err = d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
				c.ToolHooks = slices.DeleteFunc(slices.Clone(c.ToolHooks), func(h protocol.ToolHook) bool { return h.ID == req.ID })
			})
		}
		if err == nil {
			d.logger().Info("tool hook deleted", "id", req.ID)
		}
		d.recordAccess(client.actor(), protocol.AccessLogEntry{
			Action:  protocol.AccessRevoked,
			Target:  req.ID,
			Subject: "tool hook deleted",
		})(err)
		d.sendSessionReply(client, protocol.MsgToolHooksDeleteResp, sm.RequestID, protocol.ToolHooksResponse{Hooks: d.cfgMgr.Config().ToolHooks}, err)
	default:
		return false
	}
	return true
}

func (d *Daemon) saveToolHook(h protocol.ToolHook) error {
	if err := h.Validate(); err != nil {
		return err
	}
	var problem error
	_, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		// Turns that run hold the list they started with.
		hooks := slices.Clone(c.ToolHooks)
		i := slices.IndexFunc(hooks, func(other protocol.ToolHook) bool { return h.ID != "" && other.ID == h.ID })
		switch {
		case i >= 0:
			hooks[i] = h
		case h.ID != "":
			problem = errors.New("this command is no longer there")
		case len(hooks) >= maxToolHooks:
			problem = errors.New("there are too many commands around tools")
		default:
			h.ID = "hook-" + uuid.NewString()[:8]
			hooks = append(hooks, h)
		}
		if problem == nil {
			c.ToolHooks = hooks
		}
	})
	if problem != nil || err != nil {
		return errors.Join(problem, err)
	}
	d.logger().Info("tool hook saved", "id", h.ID, "when", h.When, "tools", h.Tools, "disabled", h.Disabled)
	return nil
}
