package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwarmStatus lists the swarms at work on the daemon, oldest first (ServerFeatures.SwarmStatus).
func (c *Client) SwarmStatus(ctx context.Context) ([]protocol.SwarmInfo, error) {
	var out protocol.SwarmStatusResponse
	err := c.Call(ctx, protocol.MsgSwarmStatusReq, struct{}{}, &out)
	return out.Swarms, err
}

// SwarmEvents reads one page of the swarm log, newest first (ServerFeatures.SwarmStatus).
func (c *Client) SwarmEvents(ctx context.Context, req protocol.SwarmEventsRequest) ([]protocol.SwarmEvent, error) {
	var out protocol.SwarmEventsResponse
	err := c.Call(ctx, protocol.MsgSwarmEventsReq, req, &out)
	return out.Events, err
}

// EndSwarm ends a swarm: its waiting tasks are dropped, its workers are stopped and its lead hears what is done (ServerFeatures.SwarmEnd).
func (c *Client) EndSwarm(ctx context.Context, swarmID string) error {
	return c.Call(ctx, protocol.MsgSwarmEndReq, protocol.SwarmEndRequest{SwarmID: swarmID}, nil)
}

// TellSwarm gives workers of a swarm a message of the user, all of them when to is empty (ServerFeatures.SwarmMessages).
func (c *Client) TellSwarm(ctx context.Context, swarmID string, to []string, text string) (protocol.SwarmMessageResponse, error) {
	var out protocol.SwarmMessageResponse
	err := c.Call(ctx, protocol.MsgSwarmMessageReq, protocol.SwarmMessageRequest{SwarmID: swarmID, To: to, Text: text}, &out)
	return out, err
}
