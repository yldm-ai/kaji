//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSwarmRPC serves swarm.*.
func (d *Daemon) handleSwarmRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSwarmStatusReq:
		d.sendSessionReply(client, protocol.MsgSwarmStatusResp, sm.RequestID, protocol.SwarmStatusResponse{Swarms: d.sessions.SwarmStatus()}, nil)
	case protocol.MsgSwarmEventsReq:
		var req protocol.SwarmEventsRequest
		var res protocol.SwarmEventsResponse
		// A filter that does not parse must not pass for no filter.
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			res.Events, err = d.sessions.SwarmEvents(req)
		}
		d.sendSessionReply(client, protocol.MsgSwarmEventsResp, sm.RequestID, res, err)
	case protocol.MsgSwarmEndReq:
		var req protocol.SwarmEndRequest
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			err = d.sessions.EndSwarm(req.SwarmID)
			d.recordAccess(client.actor(), protocol.AccessLogEntry{Action: protocol.AccessSwarmEnded, Target: req.SwarmID})(err)
		}
		d.sendSessionReply(client, protocol.MsgSwarmEndResp, sm.RequestID, struct{}{}, err)
	case protocol.MsgSwarmMessageReq:
		var req protocol.SwarmMessageRequest
		var res session.SwarmDelivery
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			if len(req.To) == 0 {
				req.To = []string{protocol.SwarmAll}
			}
			res, err = d.sessions.TellSwarm(ctx, req.SwarmID, req.To, req.Text)
		}
		d.sendSessionReply(client, protocol.MsgSwarmMessageResp, sm.RequestID, protocol.SwarmMessageResponse{Told: res.Told, Later: res.Later, Missed: res.Missed}, err)
	default:
		return false
	}
	return true
}
