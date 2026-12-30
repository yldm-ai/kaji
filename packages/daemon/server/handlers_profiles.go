//go:build !js

package server

import "github.com/yldm-ai/kaji/packages/protocol"

// handleProfilesRPC serves the session profiles.
func (d *Daemon) handleProfilesRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgProfileListReq:
		list, err := d.profiles.ListProfiles()
		d.sendSessionReply(client, protocol.MsgProfileListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgProfileSaveReq:
		var req protocol.SessionProfile
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProfileSaveResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.profiles.SaveProfile(req)
		d.sendSessionReply(client, protocol.MsgProfileSaveResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgProfileDeleteReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.profiles.DeleteProfile(req.ID)
		d.sendSessionReply(client, protocol.MsgProfileDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)
		return true
	}
	return false
}
