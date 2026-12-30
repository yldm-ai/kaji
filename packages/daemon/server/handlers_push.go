//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handlePushRPC serves the devices that get push notifications.
func (d *Daemon) handlePushRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPushRegisterReq:
		var req protocol.PushDevice
		_ = unmarshalWireJSON(sm.Data, &req)
		dev, err := d.hub.RegisterPushDevice(req)
		d.sendSessionReply(client, protocol.MsgPushRegisterResp, sm.RequestID, dev, err)
		return true

	case protocol.MsgPushUnregisterReq:
		var req struct {
			Token string `json:"token"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.hub.UnregisterPushDevice(req.Token)
		d.sendSessionReply(client, protocol.MsgPushUnregisterResp, sm.RequestID, rawJSONRemovedTrue, err)
		return true

	case protocol.MsgPushListReq:
		list, err := d.hub.ListPushDevices()
		d.sendSessionReply(client, protocol.MsgPushListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgPushTestReq:
		var req struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		if req.Title == "" {
			req.Title = "Kaji Notification Test"
		}
		if req.Body == "" {
			req.Body = "Push notification delivery from Kaji daemon."
		}
		sent, err := d.hub.SendPushNotification(ctx, req.Title, req.Body, nil)
		d.sendSessionReply(client, protocol.MsgPushTestResp, sm.RequestID, map[string]int{"sent": sent}, err)
		return true
	}
	return false
}
