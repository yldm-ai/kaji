//go:build !js

package thread

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/client"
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

// TestPhonePullSaysWhyItIsOff opens the menu of a repository without a remote, of a branch that was never pushed and of one that was.
func TestPhonePullSaysWhyItIsOff(t *testing.T) {
	s, _ := startLive(t, nil, phoneGitPage)
	s.WaitFor("id:git-more", 3*time.Second)
	s.Press("id:git-more")
	s.WaitFor("id:git-pull", 3*time.Second)
	for _, c := range []struct {
		status protocol.CheckoutStatus
		reason string
	}{
		{protocol.CheckoutStatus{}, locales.ShipBlockNoRemote(s.state.Scope)},
		{protocol.CheckoutStatus{HasOrigin: true}, locales.ShipBlockNotPushed(s.state.Scope)},
		{protocol.CheckoutStatus{HasOrigin: true, Upstream: "origin/fix"}, ""},
	} {
		st := c.status
		st.Cwd, st.IsGitRepo, st.Branch = "/work", true, "fix"
		s.state.CheckoutStatus.Set(&st)
		s.Settle()
		if on, said := s.Enabled("id:git-pull"), c.reason != "" && s.Exists("id:git-pull >> text:"+c.reason); on != (c.reason == "") || said == on {
			t.Errorf("%+v: pull can run %v, and says why not %v, want %q", c.status, on, said, c.reason)
		}
	}
}

// TestPhoneSaysWhyPullRequestsAreNotListed has the host refuse the list, which says nothing about whether there are any.
func TestPhoneSaysWhyPullRequestsAreNotListed(t *testing.T) {
	s, _ := startLive(t, nil, phoneGitPage)
	s.WaitFor("id:git-more", 3*time.Second)
	s.Press("id:git-more")
	s.WaitFor("id:git-open-prs-btn", 3*time.Second)
	s.Press("id:git-open-prs-btn")
	s.WaitFor("id:git-open-prs-drawer >> text:refused", 3*time.Second)
	if none := locales.GitNoOpenPRs(s.state.Scope); s.Exists("text:" + none) {
		t.Errorf("a list that could not be read says %q", none)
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

// leavableGitPage is the page of commits and the pull request, which the user leaves and opens again as away says.
func leavableGitPage(away **core.Signal[bool]) func(*core.Scope, *state.AppState) core.Node {
	return func(cx *core.Scope, app *state.AppState) core.Node {
		*away = core.NewSignal(cx, false)
		return core.Group{core.Show{When: (*away).Get, Then: func(*core.Scope) core.Node { return core.Text{Content: "Another page"} }, Else: func(cx *core.Scope) core.Node { return phoneGitPage(cx, app) }}, ui.Toasts{Toaster: app.Toasts}}
	}
}

func (s phoneScene) reads(t *testing.T, when, field, want string) {
	t.Helper()
	s.WaitFor("id:"+field, 3*time.Second)
	if got := s.Find("id:" + field).Text; got != want {
		t.Errorf("%s, %s reads %q, want %q", when, field, got, want)
	}
}

// TestPhonePullRequestTextsWaitForTheirPage leaves the page with a pull request half written, and has the model write one while the user types.
func TestPhonePullRequestTextsWaitForTheirPage(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, nil, leavableGitPage(&away))
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix"})
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-title", 3*time.Second)
	host.hold(protocol.MsgMetadataPullRequestReq)
	s.Press("id:git-pr-generate")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgMetadataPullRequestReq) == 1 })
	s.Type("id:git-pr-title", "Fix the login")
	host.release(protocol.MsgMetadataPullRequestReq, 0, protocol.MetadataPullRequestResponse{Title: "Update files", Body: "Changes the session check."})
	s.WaitUntil(3*time.Second, func() bool { return s.Find("id:git-pr-body").Text == "Changes the session check." })
	s.reads(t, "after the model wrote", "git-pr-title", "Fix the login")

	away.Set(true)
	s.WaitFor("text:Another page", 3*time.Second)
	away.Set(false)
	s.WaitForGone("text:Another page", 3*time.Second)
	s.reads(t, "back on the page", "git-pr-title", "Fix the login")
	s.reads(t, "back on the page", "git-pr-body", "Changes the session check.")
}

// TestPhoneReviewWrittenWhileOneIsSentStays goes on writing before the forge has the review, and leaves the page with the next one.
func TestPhoneReviewWrittenWhileOneIsSentStays(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, nil, leavableGitPage(&away))
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open"}})
	open := func() {
		t.Helper()
		s.WaitFor("id:git-more", 3*time.Second)
		s.Settle()
		s.Press("id:git-more")
		s.WaitFor("id:btn-pr-review", 3*time.Second)
		s.Press("id:btn-pr-review")
		s.WaitFor("id:pr-review-body", 3*time.Second)
	}
	open()
	host.hold(protocol.MsgForgePRReviewSubmitReq)
	s.Type("id:pr-review-body", "Please add a test.")
	s.Press("id:btn-pr-review-submit")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgForgePRReviewSubmitReq) == 1 })
	s.Type("id:pr-review-body", " And a note.")
	host.release(protocol.MsgForgePRReviewSubmitReq, 0, nil)
	s.WaitFor("text:Review submitted", 3*time.Second)
	s.Settle()
	s.reads(t, "after the first review was sent", "pr-review-body", "Please add a test. And a note.")

	away.Set(true)
	s.WaitFor("text:Another page", 3*time.Second)
	away.Set(false)
	s.WaitForGone("text:Another page", 3*time.Second)
	open()
	s.reads(t, "back on the page", "pr-review-body", "Please add a test. And a note.")
}

// TestPhoneClosesAGitFailure closes what an earlier step failed with, which stood over the next step until that was run.
func TestPhoneClosesAGitFailure(t *testing.T) {
	s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node { return newPhoneShip(cx, app).failure(cx, 3) })
	app := s.state
	app.Scope.Post(func() {
		app.Ship.Run(state.ShipCommit, 5*time.Second, func(context.Context, *client.Client, protocol.Workspace, func(state.ShipStage)) (state.ShipResult, error) {
			return state.ShipResult{}, errors.New("the hook failed")
		})
	})
	s.WaitFor("id:ship-error >> text:/the hook failed/", 5*time.Second)
	s.Press("id:ship-error-close")
	s.WaitForGone("id:ship-error", 3*time.Second)
}
