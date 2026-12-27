//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/secretsview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSavedSecretClosesOnlyItsOwnForm cancels a secret that is on its way and types the next one, which the answer to the first must leave alone.
func TestSavedSecretClosesOnlyItsOwnForm(t *testing.T) {
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.Scroll{Children: []core.Node{secretsview.Section(cx, app, secretsview.Options{TestID: "secrets", Scope: protocol.SecretScopeDaemon})}}
	})
	s.state.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
		info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermDaemonManage}}
		return info
	})
	s.Settle()
	host.hold(protocol.MsgSecretSetReq)
	write := func(name, value string) {
		t.Helper()
		s.Press("id:secrets-add")
		s.WaitFor("id:secrets-name", 3*time.Second)
		s.Type("id:secrets-name", name)
		s.Type("id:secrets-value", value)
	}
	write("FIRST", "first-value-1234")
	s.Press("id:secrets-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSecretSetReq) == 1 })
	s.Press("id:secrets-cancel")
	s.WaitForGone("id:secrets-name", 3*time.Second)
	write("SECOND", "second-value-1234")
	host.release(protocol.MsgSecretSetReq, 0, protocol.SecretInfo{Name: "FIRST", Scope: protocol.SecretScopeDaemon})
	s.afterAnswers(t)
	s.Advance(time.Second)
	if !s.Exists("id:secrets-name") || s.Find("id:secrets-name").Text != "SECOND" || s.Find("id:secrets-value").Text != "second-value-1234" {
		t.Error("the answer to the first secret takes away the second one")
	}
	s.Press("id:secrets-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSecretSetReq) == 2 })
	host.release(protocol.MsgSecretSetReq, 1, protocol.SecretInfo{Name: "SECOND", Scope: protocol.SecretScopeDaemon})
	s.WaitForGone("id:secrets-name", 3*time.Second)
}
