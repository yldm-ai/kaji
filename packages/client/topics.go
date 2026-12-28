package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetWorkspaceTopic moves a workspace to a topic, "" for none, and returns the saved workspace.
func (c *Client) SetWorkspaceTopic(ctx context.Context, workspaceID, topic string) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceTopicSetReq, protocol.WorkspaceTopicSetRequest{WorkspaceID: workspaceID, Topic: topic}, &out)
	return out, err
}

// RenameTopic gives the workspaces of a topic another one, or none when to is empty.
func (c *Client) RenameTopic(ctx context.Context, topic, to string) error {
	return c.Call(ctx, protocol.MsgWorkspaceTopicRenameReq, protocol.WorkspaceTopicRenameRequest{Topic: topic, To: to}, nil)
}

// SortTopics has the daemon's metadata model sort the workspaces that have no topic yet, and with anew all but those the user sorted. It returns once they are sorted.
func (c *Client) SortTopics(ctx context.Context, anew bool) error {
	return c.Call(ctx, protocol.MsgWorkspaceTopicSortReq, protocol.WorkspaceTopicSortRequest{Anew: anew}, nil)
}
