//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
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

// simulatorsFirstWait is how long the status of a computer waits for the first look for simulators.
const simulatorsFirstWait = time.Second

// simulatorsKnown is what canSimulate found last.
type simulatorsKnown struct {
	mu  sync.Mutex
	at  time.Time
	any bool
	// looking is open while a look is under way, and nil otherwise.
	looking chan struct{}
}

// canSimulate reports whether this computer has a simulator or emulator that it can run. Xcode takes half a minute to name its simulators while several run, so the last answer counts until the next one is there.
func (d *Daemon) canSimulate() bool {
	if d.simulators == nil {
		return false
	}
	k := &d.simulatorsKnown
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.looking == nil && (k.at.IsZero() || time.Since(k.at) > simulatorsKnownFor) {
		k.looking = make(chan struct{})
		go d.lookForSimulators(k.looking)
	}
	if k.at.IsZero() {
		looking := k.looking
		k.mu.Unlock()
		select {
		case <-looking:
		case <-time.After(simulatorsFirstWait):
		}
		k.mu.Lock()
	}
	return k.any
}

func (d *Daemon) lookForSimulators(done chan struct{}) {
	found := slices.ContainsFunc(d.simulators.List(context.Background()), func(s protocol.RemoteSimulator) bool {
		return s.State != protocol.RemoteSimulatorUnsupported
	})
	k := &d.simulatorsKnown
	k.mu.Lock()
	defer k.mu.Unlock()
	k.any, k.at, k.looking = found, time.Now(), nil
	close(done)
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
		if err == nil && req.On {
			err = d.simulatorStartBlocked()
		}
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

// simulatorStartBlocked refuses to boot or start a simulator while a rollout build is running or host pressure is severe.
func (d *Daemon) simulatorStartBlocked() error {
	if active, ok := devrelease.ActiveRolloutInHome(d.cfgMgr.HomeDir()); ok {
		desc := "a rollout build is running"
		if active.Version != "" {
			desc = fmt.Sprintf("rollout build %s is running", active.Version)
		} else if len(active.Commit) >= 8 {
			desc = fmt.Sprintf("rollout build for %s is running", active.Commit[:8])
		}
		return fmt.Errorf("cannot start simulator while %s (pid %d); try again once it finishes", desc, active.PID)
	}
	if d.resources != nil {
		if p := d.resources.Pressure(); p != nil && p.Severity == protocol.PressureSevere {
			return fmt.Errorf("cannot start simulator while host %s pressure is severe; wait for load to drop", p.Kind)
		}
	}
	return nil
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
