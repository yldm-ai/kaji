//go:build !js

package server

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Refused here, a request never reaches the part of a sign-in that goes on without its caller.
func TestOnlyManagersSignInToServices(t *testing.T) {
	for _, preset := range []protocol.AccessPreset{protocol.PresetViewer, protocol.PresetOperator} {
		names, _ := protocol.PresetPermissions(preset)
		perms := newSessionPermissions(names)
		for _, msg := range []string{protocol.MsgProviderAuthStartReq, protocol.MsgProviderAuthCompleteReq, protocol.MsgProviderAuthCancelReq, protocol.MsgProviderAuthSaveTokenReq, protocol.MsgProviderAuthDisconnectReq, protocol.MsgProviderAuthProxyReq} {
			if perms.allowsInbound(msg) {
				t.Errorf("%s may send %s", preset, msg)
			}
		}
	}
}
