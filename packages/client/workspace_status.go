package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetWorkspaceStatus patches a workspace's status comment and Kanban board column and returns the saved workspace.
func (c *Client) SetWorkspaceStatus(ctx context.Context, req protocol.WorkspaceStatusRequest) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceStatusSetReq, req, &out)
	return out, err
}

// SetWorkspaceBoardStatus updates a workspace's Orca-style Kanban board column.
func (c *Client) SetWorkspaceBoardStatus(ctx context.Context, workspaceID string, status protocol.WorkspaceBoardStatus) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceBoardStatusReq, protocol.WorkspaceBoardStatusRequest{
		WorkspaceID: workspaceID,
		Status:      status,
	}, &out)
	return out, err
}
