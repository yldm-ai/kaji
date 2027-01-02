//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlPhoneUITimeout is how long the control computer may take to say what it hands out.
const controlPhoneUITimeout = 15 * time.Second

// startPhoneUI tells the phones when another user interface was published for them, or when it was turned on or off here.
func (d *Daemon) startPhoneUI() {
	ctx, stop := context.WithCancel(context.Background())
	d.stopPhoneUI = stop
	if err := d.phoneUI.Watch(ctx, d.logger(), func(ui protocol.PhoneUI) {
		d.logger().Info("the phone's user interface changed", "revision", ui.Revision, "version", ui.Version)
		if d.passesPhoneUI() {
			// This computer has nothing of its own any more, but the control computer may. Without an answer the phones keep what they have, as when they ask.
			var err error
			if ui, err = d.controlPhoneUI(ctx); err != nil || !d.passesPhoneUI() {
				return
			}
		}
		d.broadcastSessionEvent(protocol.MsgPhoneUIChanged, ui)
	}); err != nil {
		d.logger().Error("phones only hear of a new user interface when they connect", "error", err)
	}
}

// errNoPhoneUI keeps a phone at what it shows. An empty answer would have it go back to its own user interface.
var errNoPhoneUI = errors.New("the control computer, which has the user interface for phones, does not answer")

// passesPhoneUI reports whether phones get here what the control computer hands out, as this computer has nothing of its own for them. So one computer of a fleet publishes for all.
func (d *Daemon) passesPhoneUI() bool {
	if d.isControl() {
		return false
	}
	ui, err := d.phoneUI.Current()
	if err != nil || ui.Revision != "" {
		return false
	}
	phones, err := d.phoneUI.Phones()
	return err == nil && phones != protocol.PhoneUIOff
}

// controlPhoneUI asks the control computer what it hands out.
func (d *Daemon) controlPhoneUI(ctx context.Context) (protocol.PhoneUI, error) {
	cl, _, err := d.controlLink()
	if err != nil {
		return protocol.PhoneUI{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, controlPhoneUITimeout)
	defer cancel()
	return cl.PhoneUI(ctx)
}

// controlPhoneUIChanged tells the phones here what the control computer hands out now.
func (d *Daemon) controlPhoneUIChanged(hostID string, data json.RawMessage) {
	h, ok := d.conn.links.Resolve(hostID)
	if !ok || h.ServerID == "" || h.ServerID != d.conn.fleet.Control() || !d.passesPhoneUI() {
		return
	}
	var ui protocol.PhoneUI
	if json.Unmarshal(data, &ui) == nil {
		d.broadcastSessionEvent(protocol.MsgPhoneUIChanged, ui)
	}
}

func (d *Daemon) handlePhoneUIRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPhoneUIReq:
		if !client.viaLink() && d.passesPhoneUI() {
			if !d.passToControl(ctx, client, sm, protocol.MsgPhoneUIResp) {
				d.sendSessionReply(client, protocol.MsgPhoneUIResp, sm.RequestID, nil, errNoPhoneUI)
			}
			return true
		}
		ui, err := d.phoneUI.Current()
		d.sendSessionReply(client, protocol.MsgPhoneUIResp, sm.RequestID, ui, err)
	case protocol.MsgPhoneUIReadReq:
		var req protocol.PhoneUIReadRequest
		var data []byte
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			data, err = d.phoneUI.ReadChunk(req.SHA256, req.Offset)
		}
		if errors.Is(err, phoneui.ErrGone) && d.passToControl(ctx, client, sm, protocol.MsgPhoneUIReadResp) {
			return true
		}
		d.sendSessionReply(client, protocol.MsgPhoneUIReadResp, sm.RequestID, protocol.PhoneUIReadResponse{Data: data}, err)
	default:
		return false
	}
	return true
}
