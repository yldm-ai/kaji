//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonComputerAppsRefusesEmptyForget(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgRemoteDesktopStatusReq: protocol.RemoteDesktopStatus{},
		protocol.MsgDaemonConfigGetReq:     protocol.DaemonConfig{ComputerUseAsks: true},
	})
	cliFails(t, addr, "--forget needs an app ID", "daemon", "computer-apps", "--forget", "")
	cliFails(t, addr, "--forget needs an app ID", "daemon", "computer-apps", "--forget", "   ")
}
