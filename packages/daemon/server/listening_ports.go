//go:build !js

package server

import (
	"context"
	"sort"

	"github.com/yldm-ai/kaji/packages/daemon/workspace/ports"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleListeningPortsRPC lists the TCP ports that programs on the host listen on, matched to workspaces.
func (d *Daemon) handleListeningPortsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPortsListReq:
		var req protocol.PortsListRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		wss, _ := d.store.ListWorkspaces(false)
		hints := make([]ports.WorkspaceHint, 0, len(wss)+1)
		for _, w := range wss {
			hints = append(hints, ports.WorkspaceHint{ID: w.ID, Cwd: w.Cwd})
		}
		if req.Cwd != "" {
			hints = append(hints, ports.WorkspaceHint{ID: req.WorkspaceID, Cwd: req.Cwd})
		}
		found, err := ports.Scan(ctx, hints)
		if req.WorkspaceID != "" {
			// Prioritize matching workspace ports first while keeping all visible.
			sort.SliceStable(found, func(i, j int) bool {
				mi := found[i].WorkspaceID == req.WorkspaceID
				mj := found[j].WorkspaceID == req.WorkspaceID
				if mi != mj {
					return mi
				}
				return found[i].Port < found[j].Port
			})
		}
		d.sendSessionReply(client, protocol.MsgPortsListResp, sm.RequestID, found, err)
		return true
	}
	return false
}
