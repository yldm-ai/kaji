package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// DaemonVersions returns which version of the daemon runs and what can take its place.
func (c *Client) DaemonVersions(ctx context.Context) (protocol.DaemonVersions, error) {
	var out protocol.DaemonVersions
	return out, c.Call(ctx, protocol.MsgDaemonVersionStatusReq, nil, &out)
}

// DaemonVersionAction starts an action. It may replace the daemon that answers, so the connection can drop; follow DaemonVersions for the outcome.
func (c *Client) DaemonVersionAction(ctx context.Context, action string) error {
	return c.Call(ctx, protocol.MsgDaemonVersionActionReq, protocol.DaemonVersionAction{Action: action}, nil)
}
