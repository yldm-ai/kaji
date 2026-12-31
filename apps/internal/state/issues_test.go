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
