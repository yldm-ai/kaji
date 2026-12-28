//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOpenPullRequestRowsShowWhatWasLoadedLast loads the open pull requests again after one got another title and branch.
func TestOpenPullRequestRowsShowWhatWasLoadedLast(t *testing.T) {
	s, host := startLive(t, gitPage)
	load := func(title, branch string) {
		host.answer(protocol.MsgForgePRListReq, []protocol.PullRequestInfo{{Number: 7, Title: title, State: "open", HeadBranch: branch}})
		s.Press("id:git-open-prs-btn")
	}
	load("Fix the login", "fix/login")
	s.WaitFor("id:btn-pr-checkout-7", 3*time.Second)
	s.Press("id:git-open-prs-btn")
	s.WaitForGone("id:btn-pr-checkout-7", 3*time.Second)
	asked := host.count(protocol.MsgForgePRListReq)
	load("Keep the session", "fix/session")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgForgePRListReq) > asked })
	s.WaitFor("text:Keep the session", 3*time.Second)
	s.WaitFor("text:fix/session", 3*time.Second)
}
