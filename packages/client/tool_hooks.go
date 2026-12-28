package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolHooks returns the owner's commands around tools in the order they run. It and the calls that change them need the right to manage the access to the host.
func (c *Client) ToolHooks(ctx context.Context) ([]protocol.ToolHook, error) {
	var out protocol.ToolHooksResponse
	err := c.Call(ctx, protocol.MsgToolHooksListReq, struct{}{}, &out)
	return out.Hooks, err
}

// SaveToolHook adds h, or replaces the one with its ID, and returns all of them.
func (c *Client) SaveToolHook(ctx context.Context, h protocol.ToolHook) ([]protocol.ToolHook, error) {
	var out protocol.ToolHooksResponse
	err := c.Call(ctx, protocol.MsgToolHooksSaveReq, protocol.ToolHookSaveRequest{Hook: h}, &out)
	return out.Hooks, err
}

// DeleteToolHook removes one and returns those that are left.
func (c *Client) DeleteToolHook(ctx context.Context, id string) ([]protocol.ToolHook, error) {
	var out protocol.ToolHooksResponse
	err := c.Call(ctx, protocol.MsgToolHooksDeleteReq, protocol.ToolHookDeleteRequest{ID: id}, &out)
	return out.Hooks, err
}
