package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteSimulators lists the simulators and emulators installed on the daemon's machine.
func (c *Client) RemoteSimulators(ctx context.Context) ([]protocol.RemoteSimulator, error) {
	var out protocol.RemoteSimulatorList
	err := c.Call(ctx, protocol.MsgRemoteSimulatorsReq, nil, &out)
	return out.Simulators, err
}

// SetRemoteSimulator starts a simulator or shuts it down and returns the list, without waiting for it to be done.
func (c *Client) SetRemoteSimulator(ctx context.Context, req protocol.RemoteSimulatorSetRequest) ([]protocol.RemoteSimulator, error) {
	var out protocol.RemoteSimulatorList
	err := c.Call(ctx, protocol.MsgRemoteSimulatorSetReq, req, &out)
	return out.Simulators, err
}

// PressRemoteDevice presses a button of a device display, such as protocol.RemoteDeviceVolumeUp.
func (c *Client) PressRemoteDevice(ctx context.Context, displayID int, button string) error {
	return c.Call(ctx, protocol.MsgRemoteDevicePressReq, protocol.RemoteDevicePressRequest{DisplayID: displayID, Button: button}, nil)
}

// RemoteDeviceShot takes a picture of a device display in its full size.
func (c *Client) RemoteDeviceShot(ctx context.Context, displayID int) (protocol.RemoteDeviceShot, error) {
	var out protocol.RemoteDeviceShot
	err := c.Call(ctx, protocol.MsgRemoteDeviceShotReq, protocol.RemoteDeviceShotRequest{DisplayID: displayID}, &out)
	return out, err
}
