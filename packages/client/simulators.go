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

// InstallRemoteDeviceAPK installs an APK onto an attached Android device display.
func (c *Client) InstallRemoteDeviceAPK(ctx context.Context, req protocol.RemoteDeviceInstallRequest) (protocol.RemoteDeviceInstallResponse, error) {
	var out protocol.RemoteDeviceInstallResponse
	err := c.Call(ctx, protocol.MsgRemoteDeviceInstallReq, req, &out)
	return out, err
}

// RemoteDeviceLogcat reads or clears logcat from an attached Android device display.
func (c *Client) RemoteDeviceLogcat(ctx context.Context, req protocol.RemoteDeviceLogcatRequest) (protocol.RemoteDeviceLogcatResponse, error) {
	var out protocol.RemoteDeviceLogcatResponse
	err := c.Call(ctx, protocol.MsgRemoteDeviceLogcatReq, req, &out)
	return out, err
}

// RemoteWindows lists the windows open on the daemon's machine, the ones that were in front last first.
func (c *Client) RemoteWindows(ctx context.Context) ([]protocol.RemoteWindow, error) {
	var out protocol.RemoteWindowList
	err := c.Call(ctx, protocol.MsgRemoteWindowsReq, nil, &out)
	return out.Windows, err
}

// ShowRemoteWindow brings a window of the list to the front.
func (c *Client) ShowRemoteWindow(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgRemoteWindowFrontReq, protocol.RemoteWindowFrontRequest{ID: id}, nil)
}
