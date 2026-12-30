//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleUsageRPC serves the quotas of the providers and what the daemon's sessions used.
func (d *Daemon) handleUsageRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgUsageSnapshotReq:
		var req struct {
			Refresh bool `json:"refresh"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		snaps := d.usage.Snapshot(ctx, req.Refresh)
		d.sendSessionReply(client, protocol.MsgUsageSnapshotResp, sm.RequestID, snaps, nil)
		return true

	case protocol.MsgUsageHistoryReq:
		var req protocol.UsageHistoryRequest
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			err = req.Validate()
		}
		var out protocol.UsageHistory
		if err == nil {
			out, err = d.store.UsageHistory(req.Starts)
		}
		d.sendSessionReply(client, protocol.MsgUsageHistoryResp, sm.RequestID, out, err)
		return true
	}
	return false
}
