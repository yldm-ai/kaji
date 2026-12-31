//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTaskDrawerSaysWhyItListsNothing has the host refuse the issues of Linear, as it does without an account, and then list one.
func TestTaskDrawerSaysWhyItListsNothing(t *testing.T) {
	s, host := startLive(t, gitPage)
	host.hold(protocol.MsgLinearIssueListReq)
	s.state.OpenTaskDrawer(state.TaskSourceLinear)
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgLinearIssueListReq) == 1 })
	s.WaitFor("id:git-issues-section", 3*time.Second)
	s.Settle()
	const none = "text:No open issues loaded (requires gh, glab, or tea signed in to this repository's forge)"
	if s.Exists(none) {
		t.Error("the drawer says that there are no issues while it reads them")
	}
	host.refuse(protocol.MsgLinearIssueListReq, 0)
	s.WaitUntil(3*time.Second, func() bool { return s.Exists("text:"+lateRefusal) || s.Exists(none) })
	if !s.Exists("text:" + lateRefusal) {
		t.Error("the drawer does not say why the issues of Linear could not be read")
	}

	s.state.OpenTaskDrawer(state.TaskSourceLinear)
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgLinearIssueListReq) == 2 })
	host.release(protocol.MsgLinearIssueListReq, 1, []protocol.ForgeIssue{{Identifier: "OPS-7", Title: "Renew the certificate", State: "open"}})
	s.WaitFor("id:btn-issue-start-OPS-7", 3*time.Second)
	if s.Exists("text:" + lateRefusal) {
		t.Error("the reason stays over the issues that were read since")
	}
}
