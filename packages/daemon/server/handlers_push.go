//go:build !js

package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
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

// withoutPushSecrets leaves out of dev what lets others send to the phone or pass for the host: its token and all of its address but the host. Who registered it is left out too.
func withoutPushSecrets(dev protocol.PushDevice) protocol.PushDevice {
	dev.Token = pushStandIn(dev.Token)
	dev.RegisteredBy = ""
	if u, err := url.Parse(strings.TrimSpace(dev.EndpointURL)); err == nil && u.Host != "" {
		dev.EndpointURL = u.Scheme + "://" + u.Host
	} else {
		dev.EndpointURL = ""
	}
	return dev
}

// pushOwner is the principal that a push device of client belongs to, or "" when client cannot be told from others: another computer passes the sessions of all its devices on under its own name.
func pushOwner(client *wsClient) string {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.limited {
		return ""
	}
	return client.principalID
}

// unregisterPushDevice removes the device that name means for client: its token, which only the device itself and those who manage the daemon know, or what the list has in its place. That tells nothing about who asks, so it is enough only for a device that client registered.
func (d *Daemon) unregisterPushDevice(client *wsClient, name string) error {
	if !strings.HasPrefix(name, pushStandInPrefix) {
		return d.hub.UnregisterPushDevice(name)
	}
	list, err := d.hub.ListPushDevices()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(dev protocol.PushDevice) bool { return dev.Token == name || pushStandIn(dev.Token) == name })
	if i < 0 {
		return errors.New("push device not found; read the list again")
	}
	dev := list[i]
	own := dev.Token == name || dev.RegisteredBy != "" && dev.RegisteredBy == pushOwner(client)
	if !own && !client.permissions().has(protocol.PermDaemonManage) {
		return fmt.Errorf("permission denied: removing the push device of another requires %s", protocol.PermDaemonManage)
	}
	return d.hub.UnregisterPushDevice(dev.Token)
}

// validatePushEndpointForCaller rejects non-HTTPS or local/private/link-local webhook endpoints from callers without daemon.manage to prevent SSRF.
func validatePushEndpointForCaller(client *wsClient, endpoint string) error {
	raw := strings.TrimSpace(endpoint)
	if raw == "" || client.permissions().has(protocol.PermDaemonManage) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return errors.New("webhook endpoint must use https with a public host")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("webhook endpoint must not target localhost")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			return errors.New("webhook endpoint must not target a private or loopback address")
		}
	}
	return nil
}

// handlePushRPC serves the devices that get push notifications.
func (d *Daemon) handlePushRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPushRegisterReq:
		var req protocol.PushDevice
		_ = unmarshalWireJSON(sm.Data, &req)
		if err := validatePushEndpointForCaller(client, req.EndpointURL); err != nil {
			d.sendSessionReply(client, protocol.MsgPushRegisterResp, sm.RequestID, nil, err)
			return true
		}
		req.RegisteredBy = pushOwner(client)
		dev, err := d.hub.RegisterPushDevice(req)
		d.sendSessionReply(client, protocol.MsgPushRegisterResp, sm.RequestID, dev, err)
		return true

	case protocol.MsgPushUnregisterReq:
		var req struct {
			Token string `json:"token"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.unregisterPushDevice(client, req.Token)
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
		var (
			res protocol.PushTestResult
			err error
		)
		if client.permissions().has(protocol.PermDaemonManage) {
			res, err = d.hub.TestPush(ctx, req.Title, req.Body)
		} else {
			owner := pushOwner(client)
			if owner == "" {
				err = fmt.Errorf("permission denied: testing push devices requires %s", protocol.PermDaemonManage)
			} else {
				res, err = d.hub.TestPushForOwner(ctx, owner, req.Title, req.Body)
			}
		}
		d.sendSessionReply(client, protocol.MsgPushTestResp, sm.RequestID, res, err)
		return true
	}
	return false
}
