package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// GetWorkspaceEnv returns the merged per-workspace environment variables (.env + stored overrides).
func (c *Client) GetWorkspaceEnv(ctx context.Context, workspaceID string) (protocol.WorkspaceEnvResponse, error) {
	var out protocol.WorkspaceEnvResponse
	err := c.Call(ctx, protocol.MsgWorkspaceEnvGetReq, protocol.WorkspaceEnvRequest{
		WorkspaceID: workspaceID,
	}, &out)
	return out, err
}

// SetWorkspaceEnv replaces the variables kept in Kaji or, with SyncDotEnv, moves the given ones into the .env file, which then holds them alone. With Names it changes only those variables and keeps the others as the daemon has them by then.
func (c *Client) SetWorkspaceEnv(ctx context.Context, req protocol.WorkspaceEnvRequest) (protocol.WorkspaceEnvResponse, error) {
	var out protocol.WorkspaceEnvResponse
	err := c.Call(ctx, protocol.MsgWorkspaceEnvSetReq, req, &out)
	return out, err
}
