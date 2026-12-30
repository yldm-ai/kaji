//go:build !js

package server

import "github.com/yldm-ai/kaji/packages/protocol"

// handleSessionSearchRPC finds sessions by their text and by the files they touched, and lists the files of one.
func (d *Daemon) handleSessionSearchRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionSearchReq:
		var req protocol.SearchSessionsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.sessions.SearchTimeline(req)
		d.sendSessionReply(client, protocol.MsgSessionSearchResp, sm.RequestID, res, err)
		return true

	case protocol.MsgSessionFindByFileReq:
		var req protocol.FindSessionsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.sessions.FindSessions(req)
		d.sendSessionReply(client, protocol.MsgSessionFindByFileResp, sm.RequestID, res, err)
		return true

	case protocol.MsgSessionFilesReq:
		var req protocol.SessionFilesRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.sessions.SessionFiles(req.SessionID)
		d.sendSessionReply(client, protocol.MsgSessionFilesResp, sm.RequestID, res, err)
		return true
	}
	return false
}
