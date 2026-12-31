//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The issues of Linear are those of the computer's account: they are not shown for the next computer, whose account can be another.
func TestIssuesAreOfTheirComputer(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgLinearIssueListReq, []protocol.ForgeIssue{{Identifier: "OPS-7", Title: "Renew the certificate", State: "open"}})
	s.RefreshLinearIssues()
	app.WaitUntil(5*time.Second, func() bool { return len(s.LinearIssues.GetUntracked()) == 1 })
	s.swapHostLists("other")
	if got := s.LinearIssues.GetUntracked(); len(got) != 0 {
		t.Errorf("the next computer shows %+v", got)
	}
}

// The reason is shown to the user, so it names neither the request nor the permission of the protocol.
func TestIssuesSayInPlainWordsWhyTheyCannotBeRead(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	raw := "permission denied: " + protocol.MsgLinearIssueListReq + " requires workspace.read"
	d.fail(raw, protocol.MsgLinearIssueListReq)
	s.RefreshLinearIssues()
	var got string
	app.WaitUntil(5*time.Second, func() bool {
		s.Scope.Untrack(func() { got = s.IssueRead(TaskSourceLinear).Err })
		return got != ""
	})
	if want := s.friendlyErrorText(raw); got != want || got == raw {
		t.Errorf("the reason is %q, want %q", got, want)
	}
}
