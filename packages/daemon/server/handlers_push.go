//go:build !js

package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// pushStandInPrefix begins the name that stands for the token of a push device.
const pushStandInPrefix = "hidden-"

// pushStandInKey keeps the names from telling the tokens, some of which are short enough to be tried out. It lives as long as the process, since clients read the list again when they connect.
var pushStandInKey = []byte(rand.Text())

// pushStandIn is what a client that may not manage the daemon sees and sends back in place of token.
func pushStandIn(token string) string {
	mac := hmac.New(sha256.New, pushStandInKey)
	mac.Write([]byte(token))
	return pushStandInPrefix + hex.EncodeToString(mac.Sum(nil)[:16])
}

// withoutPushSecrets leaves out of dev what lets others send to the phone or pass for the host: its token and all of its address but the host.
func withoutPushSecrets(dev protocol.PushDevice) protocol.PushDevice {
	dev.Token = pushStandIn(dev.Token)
	if u, err := url.Parse(strings.TrimSpace(dev.EndpointURL)); err == nil && u.Host != "" {
		dev.EndpointURL = u.Scheme + "://" + u.Host
	} else {
		dev.EndpointURL = ""
	}
	return dev
}

// pushToken is the token that name stands for, or name itself when it is a token.
func (d *Daemon) pushToken(name string) (string, error) {
	if !strings.HasPrefix(name, pushStandInPrefix) {
		return name, nil
	}
	list, err := d.hub.ListPushDevices()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(dev protocol.PushDevice) bool { return dev.Token == name || pushStandIn(dev.Token) == name })
	if i < 0 {
		return "", errors.New("push device not found; read the list again")
	}
	return list[i].Token, nil
}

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
		token, err := d.pushToken(req.Token)
		if err == nil {
			err = d.hub.UnregisterPushDevice(token)
		}
		d.sendSessionReply(client, protocol.MsgPushUnregisterResp, sm.RequestID, rawJSONRemovedTrue, err)
		return true

	case protocol.MsgPushListReq:
		list, err := d.hub.ListPushDevices()
		if !client.permissions().has(protocol.PermDaemonManage) {
			for i := range list {
				list[i] = withoutPushSecrets(list[i])
			}
		}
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
