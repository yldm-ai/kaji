//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// startPhoneUI tells the phones when another user interface was published for them.
func (d *Daemon) startPhoneUI() {
	ctx, stop := context.WithCancel(context.Background())
	d.stopPhoneUI = stop
	if err := d.phoneUI.Watch(ctx, d.logger(), func(ui protocol.PhoneUI) {
		d.logger().Info("the phone's user interface changed", "revision", ui.Revision, "version", ui.Version)
		d.broadcastSessionEvent(protocol.MsgPhoneUIChanged, ui)
	}); err != nil {
		d.logger().Error("phones only hear of a new user interface when they connect", "error", err)
	}
}

func (d *Daemon) handlePhoneUIRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPhoneUIReq:
		ui, err := d.phoneUI.Current()
		d.sendSessionReply(client, protocol.MsgPhoneUIResp, sm.RequestID, ui, err)
	case protocol.MsgPhoneUIReadReq:
		var req protocol.PhoneUIReadRequest
		var data []byte
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			data, err = d.phoneUI.ReadChunk(req.SHA256, req.Offset)
		}
		d.sendSessionReply(client, protocol.MsgPhoneUIReadResp, sm.RequestID, protocol.PhoneUIReadResponse{Data: data}, err)
	default:
		return false
	}
	return true
}
