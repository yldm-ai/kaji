//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/demohost"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRemoteNoticeNamesOneReason has a computer without remote control, which this device may not manage either.
func TestRemoteNoticeNamesOneReason(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node { return remoteNotice(cx, s) })
	r.Post(func() {
		info := r.State.ServerInfo.GetUntracked()
		info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead}}
		r.State.ServerInfo.Set(info)
		r.State.RemoteDesktop.EndReason.Set("Pair it again with Owner access.")
	})
	r.Settle()
	r.Find("text:Kaji on this computer needs an update for remote control")
	for _, owner := range []string{"To allow it, make this device an owner in the paired devices of the computer.", "Pair it again with Owner access."} {
		if r.Exists("text:" + owner) {
			t.Errorf("an owner is asked for what the computer cannot do: %q", owner)
		}
	}
	r.Post(func() { r.State.ActiveHostID.Set(demohost.ID) })
	r.Settle()
	r.Find("text:The demo computer has no screen to show")
}
