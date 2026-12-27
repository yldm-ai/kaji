//go:build !js

package server

import (
	"encoding/json"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonVersions says what runs here and what can take its place.
func (d *Daemon) daemonVersions() protocol.DaemonVersions {
	if d.opts.Versions == nil {
		return protocol.DaemonVersions{Version: Version, Managed: true}
	}
	return d.opts.Versions()
}

// handleVersionRPC serves daemon.version.*.
func (d *Daemon) handleVersionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDaemonVersionStatusReq:
		d.sendSessionReply(client, protocol.MsgDaemonVersionStatusResp, sm.RequestID, d.daemonVersions(), nil)
		return true
	case protocol.MsgDaemonVersionActionReq:
		var req protocol.DaemonVersionAction
		err := json.Unmarshal(sm.Data, &req)
		if err == nil && d.opts.VersionAction == nil {
			err = errors.New("this daemon cannot replace itself")
			if d.opts.DesktopManaged {
				err = errors.New("the desktop app manages and updates this daemon")
			}
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgDaemonVersionActionResp, sm.RequestID, nil, err)
			return true
		}
		d.logger().Info("change of the daemon's version requested", "action", req.Action)
		// It may read and check a build, so it runs off the client's read loop.
		go func() {
			d.versionAnswer.Lock()
			defer d.versionAnswer.Unlock()
			d.sendSessionReply(client, protocol.MsgDaemonVersionActionResp, sm.RequestID, struct{}{}, d.opts.VersionAction(req))
		}()
		return true
	}
	return false
}
