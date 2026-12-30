//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleDirectorySyncRPC copies a folder between hosts: the whole sync, and the manifest, reads and writes that the other host asks for.
func (d *Daemon) handleDirectorySyncRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDirSyncReq:
		var req protocol.DirectorySyncRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.hub.SyncDirectoryWithContext(context.Background(), req)
		d.sendSessionReply(client, protocol.MsgDirSyncResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDirSyncManifestReq:
		var req protocol.DirSyncManifestRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncManifestResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.hub.BuildManifest(req.Dir, req.Exclude, d.readableTo(ctx, client))
		d.sendSessionReply(client, protocol.MsgDirSyncManifestResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDirSyncReadReq:
		var req protocol.DirSyncReadRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncReadResp, sm.RequestID, nil, err)
			return true
		}
		files, err := d.hub.ReadSyncFiles(req, d.readableTo(ctx, client))
		d.sendSessionReply(client, protocol.MsgDirSyncReadResp, sm.RequestID, protocol.DirSyncReadResponse{Files: files}, err)
		return true

	case protocol.MsgDirSyncApplyReq:
		var req protocol.DirSyncApplyRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncApplyResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.hub.ApplySyncBatch(req)
		d.sendSessionReply(client, protocol.MsgDirSyncApplyResp, sm.RequestID, res, err)
		return true
	}
	return false
}
