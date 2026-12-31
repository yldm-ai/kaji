//go:build !js

package thread

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneEndsAnOperation gives up a rebase from the card, which asks first, and goes on with it once nothing is in conflict. An older host gets neither button.
func TestPhoneEndsAnOperation(t *testing.T) {
	s, host := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		return phoneGitRecovery(cx, app)
	})
	waits := func(files ...string) {
		s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Operation: protocol.GitOperationRebase, ConflictFiles: files})
		s.Settle()
	}
	asked := func(n int, want protocol.CheckoutOperationAction) {
		t.Helper()
		s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgCheckoutOperationReq) == n })
		host.mu.Lock()
		defer host.mu.Unlock()
		var req protocol.CheckoutOperationRequest
		if err := json.Unmarshal(host.calls[protocol.MsgCheckoutOperationReq][n-1], &req); err != nil || req != (protocol.CheckoutOperationRequest{Cwd: "/work", Action: want, Operation: protocol.GitOperationRebase}) {
			t.Fatalf("asked %+v, %v", req, err)
		}
	}
	waits("login.go")
	s.WaitFor("id:git-recovery-card", 3*time.Second)
	if s.Exists("id:git-recovery-abort") || s.Exists("id:git-recovery-continue") {
		t.Fatal("an older host is asked for what it does not know")
	}
	info := s.state.ServerInfo.GetUntracked()
	info.Features.CheckoutOperation = true
	info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}}
	s.state.ServerInfo.Set(info)
	s.Settle()
	fitsPhone(t, s, 390)
	if card, send := s.Find("id:git-recovery-card").WindowFrame(), s.Find("id:git-recovery-send").WindowFrame(); send.Origin.Y+send.Size.Height > card.Origin.Y+card.Size.Height-14 {
		t.Errorf("the last button at %v does not stay inside the card at %v", send, card)
	}
	if s.Enabled("id:git-recovery-continue") {
		t.Fatal("it goes on over a conflict")
	}
	s.Press("id:git-recovery-abort")
	s.WaitFor("text:Abort the rebase?", 3*time.Second)
	s.WaitFor("text:The conflicts resolved so far are lost.", 3*time.Second)
	if host.count(protocol.MsgCheckoutOperationReq) != 0 {
		t.Fatal("it was given up before the answer")
	}
	s.Press("id:git-recovery-abort-run")
	asked(1, protocol.CheckoutOperationAbort)

	waits()
	s.WaitUntil(3*time.Second, func() bool { return s.Enabled("id:git-recovery-continue") })
	s.Press("id:git-recovery-continue")
	asked(2, protocol.CheckoutOperationContinue)
}
