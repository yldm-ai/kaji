//go:build !js

package server

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteSimulators starts and shuts down the simulators and emulators installed on this computer.
type RemoteSimulators interface {
	List(ctx context.Context) []protocol.RemoteSimulator
	// Set returns once the change is under way.
	Set(ctx context.Context, req protocol.RemoteSimulatorSetRequest) error
}

// simulatorsKnownFor is how long the daemon remembers whether there is a simulator to run. Phones ask every ten seconds while they list the computers.
const simulatorsKnownFor = time.Minute

// simulatorsKnown is what canSimulate found last.
type simulatorsKnown struct {
	mu  sync.Mutex
	at  time.Time
	any bool
}

// canSimulate reports whether this computer has a simulator or emulator that it can run.
func (d *Daemon) canSimulate() bool {
	if d.simulators == nil {
		return false
	}
	k := &d.simulatorsKnown
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.at.IsZero() || time.Since(k.at) > simulatorsKnownFor {
		k.any = slices.ContainsFunc(d.simulators.List(context.Background()), func(s protocol.RemoteSimulator) bool {
			return s.State != protocol.RemoteSimulatorUnsupported
		})
		k.at = time.Now()
	}
	return k.any
}

// handleRemoteSimulatorRPC serves the requests for simulators. They run programs on this computer for the remote desktop, so its switch counts for them too.
func (d *Daemon) handleRemoteSimulatorRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	reply, change := protocol.MsgRemoteSimulatorsResp, sm.Type == protocol.MsgRemoteSimulatorSetReq
	if change {
		reply = protocol.MsgRemoteSimulatorSetResp
	}
	if !d.cfgMgr.Config().RemoteDesktop {
		d.sendSessionReply(client, reply, sm.RequestID, nil, remotedesktop.ErrDisabled)
		return true
	}
	if d.simulators == nil {
		d.sendSessionReply(client, reply, sm.RequestID, protocol.RemoteSimulatorList{Simulators: []protocol.RemoteSimulator{}}, nil)
		return true
	}
	if change {
		var req protocol.RemoteSimulatorSetRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.simulators.Set(ctx, req)
		}
		if err != nil {
			d.sendSessionReply(client, reply, sm.RequestID, nil, err)
			return true
		}
	}
	d.sendSessionReply(client, reply, sm.RequestID, protocol.RemoteSimulatorList{Simulators: d.simulators.List(ctx)}, nil)
	return true
}

// handleRemoteDeviceRPC operates an attached device: buttons, screenshots, adb install and adb logcat.
func (d *Daemon) handleRemoteDeviceRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgRemoteDevicePressReq:
		var req protocol.RemoteDevicePressRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.remoteDesktop.PressDevice(req.DisplayID, req.Button)
		}
		d.sendSessionReply(client, protocol.MsgRemoteDevicePressResp, sm.RequestID, nil, err)
		return true
	case protocol.MsgRemoteDeviceInstallReq:
		var req protocol.RemoteDeviceInstallRequest
		err := json.Unmarshal(sm.Data, &req)
		var resp protocol.RemoteDeviceInstallResponse
		if err == nil {
			resp, err = d.remoteDesktop.InstallDeviceAPK(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgRemoteDeviceInstallResp, sm.RequestID, resp, err)
		return true
	case protocol.MsgRemoteDeviceLogcatReq:
		var req protocol.RemoteDeviceLogcatRequest
		err := json.Unmarshal(sm.Data, &req)
		var resp protocol.RemoteDeviceLogcatResponse
		if err == nil {
			resp, err = d.remoteDesktop.DeviceLogcat(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgRemoteDeviceLogcatResp, sm.RequestID, resp, err)
		return true
	default:
		var req protocol.RemoteDeviceShotRequest
		err := json.Unmarshal(sm.Data, &req)
		var shot protocol.RemoteDeviceShot
		if err == nil {
			shot, err = d.remoteDesktop.DeviceShot(req.DisplayID)
		}
		d.sendSessionReply(client, protocol.MsgRemoteDeviceShotResp, sm.RequestID, shot, err)
		return true
	}
}

// handleRemoteWindowRPC lists the open windows of this computer and brings one to the front.
func (d *Daemon) handleRemoteWindowRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type == protocol.MsgRemoteWindowsReq {
		list, err := d.remoteDesktop.Windows()
		d.sendSessionReply(client, protocol.MsgRemoteWindowsResp, sm.RequestID, protocol.RemoteWindowList{Windows: list}, err)
		return true
	}
	var req protocol.RemoteWindowFrontRequest
	err := json.Unmarshal(sm.Data, &req)
	if err == nil {
		err = d.remoteDesktop.ShowWindow(req.ID)
	}
	d.sendSessionReply(client, protocol.MsgRemoteWindowFrontResp, sm.RequestID, nil, err)
	return true
}
