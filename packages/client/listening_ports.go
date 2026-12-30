package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListListeningPorts discovers active local TCP listeners matched to workspaces.
func (c *Client) ListListeningPorts(ctx context.Context, workspaceID, cwd string) ([]protocol.ListeningPort, error) {
	var out []protocol.ListeningPort
	err := c.Call(ctx, protocol.MsgPortsListReq, protocol.PortsListRequest{
		WorkspaceID: workspaceID,
		Cwd:         cwd,
	}, &out)
	return out, err
}
