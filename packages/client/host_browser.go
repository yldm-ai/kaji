package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// HostBrowserStatus asks the host for the browser it can run by itself.
func (c *Client) HostBrowserStatus(ctx context.Context) (protocol.HostBrowserStatus, error) {
	var out protocol.HostBrowserStatus
	return out, c.Call(ctx, protocol.MsgHostBrowserStatusReq, nil, &out)
}
