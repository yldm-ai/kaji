//go:build !js

package thread

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneAddsTheCheckThatIsOpen adds two failed checks of one name to the chat, as one workflow run for the push and for the pull request has them.
func TestPhoneAddsTheCheckThatIsOpen(t *testing.T) {
	s, _ := startLive(t, nil, phoneGitPage)
	urls := []string{"https://example.com/runs/1", "https://example.com/runs/2"}
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open", Checks: []protocol.CICheck{{Name: "unit", Conclusion: "failure", URL: urls[0]}, {Name: "unit", Conclusion: "failure", URL: urls[1]}}}})
	for i, url := range urls {
		row := "id:git-check-unit >> nth=" + strconv.Itoa(i)
		s.WaitFor(row, 3*time.Second)
		s.Press(row)
		s.WaitFor("id:btn-pr-check-attach", 3*time.Second)
		s.Press("id:btn-pr-check-attach")
		s.WaitForGone("id:btn-pr-check-attach", 3*time.Second)
		if added := s.state.PendingAttachments.GetUntracked(); len(added) != i+1 || !strings.Contains(added[i].Data, url) {
			t.Fatalf("check %d added %+v", i+1, added)
		}
	}
}

// TestPhoneBranchNameOutlivesARefusal has the host refuse a branch from the sheets of the phone, as git does for a name that is taken.
func TestPhoneBranchNameOutlivesARefusal(t *testing.T) {
	s, host := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.Group{phoneGitPage(cx, app), ui.Toasts{Toaster: app.Toasts}}
	})
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix"})
	s.Settle()
	refused := func(id, name, kind string) {
		t.Helper()
		s.WaitFor("id:"+id+"-input", 3*time.Second)
		s.Clear("id:" + id + "-input")
		s.Type("id:"+id+"-input", name)
		// The page itself says which of its loads the host refused.
		s.state.Toasts.DismissAll()
		// The same reason told again takes the place of a toast that is still leaving.
		s.Advance(time.Second)
		s.Settle()
		before := len(s.Query("text:refused"))
		s.Press("id:" + id + "-submit")
		s.WaitUntil(3*time.Second, func() bool { return host.count(kind) == 1 })
		s.WaitUntil(3*time.Second, func() bool { return len(s.Query("text:refused")) > before })
		s.Settle()
		if !s.Exists("id:"+id+"-input") || s.Find("id:"+id+"-input").Text != name {
			t.Errorf("%s lost the name the host refused", id)
		}
	}
	s.state.Ship.RenameOpen.Set(true)
	refused("git-rename-branch", "feat/session", protocol.MsgCheckoutRenameBranchReq)
	s.state.Ship.RenameOpen.Set(false)
	s.WaitForGone("id:git-rename-branch-input", 3*time.Second)
	s.Press("id:git-more")
	s.WaitFor("id:git-new-branch-btn", 3*time.Second)
	s.Press("id:git-new-branch-btn")
	refused("git-new-branch", "feat/login", protocol.MsgCheckoutSwitchReq)
}
