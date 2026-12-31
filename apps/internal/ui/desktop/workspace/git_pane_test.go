//go:build !js

package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func gitPage(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, app, state.PaneGit), ui.Toasts{Toaster: app.Toasts}}}
}

// startTwoWorkspaces is page on the workspace w of a host that has a second one, x, in another folder.
func startTwoWorkspaces(t *testing.T, page func(*core.Scope, *state.AppState) core.Node) (liveScene, *recordingHost) {
	t.Helper()
	s, host := startLive(t, page)
	s.state.Workspaces.Update(func(all []protocol.Workspace) []protocol.Workspace {
		return append(all[:len(all):len(all)], protocol.Workspace{ID: "x", Title: "Another project", Cwd: "/other"})
	})
	s.Settle()
	return s, host
}

func (s liveScene) selectWorkspace(id string) {
	s.state.SelectedWorkspaceID.Set(id)
	s.Settle()
}

// TestGitPaneKeepsToItsWorkspace has both workspaces show the Git pane, so choosing the other one does not take the pane away.
func TestGitPaneKeepsToItsWorkspace(t *testing.T) {
	s, host := startTwoWorkspaces(t, gitPage)
	host.answer(protocol.MsgForgePRListReq, []protocol.PullRequestInfo{{Number: 7, Title: "Fix the login", State: "open", HeadBranch: "fix/login"}})
	s.Press("id:git-open-prs-btn")
	s.WaitFor("id:btn-pr-checkout-7", 3*time.Second)
	s.Press("id:git-new-branch-btn")
	s.WaitFor("id:git-new-branch-input", 3*time.Second)
	if got := s.Find("id:git-new-branch-input").Props.Label; got != "New branch" {
		t.Errorf("the field of a new branch is called %q", got)
	}
	s.Type("id:git-new-branch-input", "feat/login")
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-title", 3*time.Second)
	s.Type("id:git-pr-title", "Fix the login")
	s.Settle()

	s.selectWorkspace("x")
	if s.Exists("id:btn-pr-checkout-7") {
		t.Error("the pull requests of the first project can be checked out in the second")
	}
	if s.Exists("id:git-new-branch-input") {
		t.Error("the branch being named for the first project is offered in the second")
	}
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-title", 3*time.Second)
	if got := s.Find("id:git-pr-title").Text; got != "" {
		t.Errorf("the pull request of the second project is titled %q", got)
	}
}

// TestPullRequestClosesOnlyItsOwnForm opens the form of another workspace while the first one's pull request is still being created.
func TestPullRequestClosesOnlyItsOwnForm(t *testing.T) {
	s, host := startTwoWorkspaces(t, gitPage)
	host.hold(protocol.MsgCheckoutPRCreateReq)
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-submit", 3*time.Second)
	s.Press("id:git-pr-submit")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgCheckoutPRCreateReq) == 1 })

	s.selectWorkspace("x")
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-title", 3*time.Second)
	s.Type("id:git-pr-title", "Speed up the build")
	host.release(protocol.MsgCheckoutPRCreateReq, 0, protocol.PullRequestInfo{Number: 7})
	s.WaitFor("text:Created pull request", 3*time.Second)
	s.Settle()
	if !s.Exists("id:git-pr-title") || s.Find("id:git-pr-title").Text != "Speed up the build" {
		t.Error("the first workspace's pull request closed the form of the second")
	}
}

// TestCheckShowsItsOwnLog opens a second failed check before the host has answered for the first, whose answer then comes last.
func TestCheckShowsItsOwnLog(t *testing.T) {
	s, host := startLive(t, gitPage)
	host.hold(protocol.MsgCheckoutCheckDetailsReq)
	host.answer(protocol.MsgPullRequestTimelineReq, protocol.PullRequestTimelineResponse{})
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open", Checks: []protocol.CICheck{{Name: "lint", Conclusion: "failure"}, {Name: "unit", Conclusion: "failure"}}}})
	open := func(name string, n int) {
		t.Helper()
		s.WaitFor("text:"+name, 3*time.Second)
		s.Press("text:" + name)
		s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgCheckoutCheckDetailsReq) == n })
		s.WaitFor("id:git-check-details-dialog", 3*time.Second)
	}
	open("lint", 1)
	s.Back()
	s.WaitForGone("id:git-check-details-dialog", 3*time.Second)
	open("unit", 2)

	host.release(protocol.MsgCheckoutCheckDetailsReq, 1, protocol.CheckDetails{Name: "unit", FailedJobs: []protocol.CheckFailedJob{{JobID: 2, Name: "unit job"}}})
	s.WaitFor("id:git-check-job-2", 3*time.Second)
	host.release(protocol.MsgCheckoutCheckDetailsReq, 0, protocol.CheckDetails{Name: "lint", FailedJobs: []protocol.CheckFailedJob{{JobID: 1, Name: "lint job"}}})
	// This request goes out after the late answer, so once it has been answered the late one has arrived too.
	if _, err := s.state.Client().PullRequestTimeline(t.Context(), "/work", 7); err != nil {
		t.Fatal(err)
	}
	s.Settle()
	if s.Exists("id:git-check-job-1") || !s.Exists("id:git-check-job-2") {
		t.Error("the unit check shows the log of the lint check")
	}
}

// TestBranchNameOutlivesARefusal has the host refuse the branch, as git does for a name that is taken.
func TestBranchNameOutlivesARefusal(t *testing.T) {
	s, host := startLive(t, gitPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix"})
	s.Settle()
	refused := func(input, name, kind string) {
		t.Helper()
		s.WaitFor("id:"+input, 3*time.Second)
		s.Clear("id:" + input)
		s.Type("id:"+input, name)
		// The page itself says which of its loads the host refused.
		s.state.Toasts.DismissAll()
		// The same reason told again takes the place of a toast that is still leaving.
		s.Advance(time.Second)
		s.Settle()
		before := len(s.Query("text:refused"))
		s.Submit("id:" + input)
		s.WaitUntil(3*time.Second, func() bool { return host.count(kind) == 1 })
		s.WaitUntil(3*time.Second, func() bool { return len(s.Query("text:refused")) > before })
		s.Settle()
		if !s.Exists("id:"+input) || s.Find("id:"+input).Text != name {
			t.Errorf("%s lost the name the host refused", input)
		}
	}
	s.Press("id:git-new-branch-btn")
	refused("git-new-branch-input", "feat/login", protocol.MsgCheckoutSwitchReq)
	s.state.Ship.RenameOpen.Set(true)
	refused("git-rename-branch-input", "feat/session", protocol.MsgCheckoutRenameBranchReq)
}

// TestGitSaysWhenThereIsNoConnection pulls and renames the branch after the connection is lost.
func TestGitSaysWhenThereIsNoConnection(t *testing.T) {
	s, host := startLive(t, gitPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Upstream: "origin/fix", Behind: 1})
	s.WaitFor("id:git-pull", 3*time.Second)
	host.leave(s)
	message := "text:" + locales.DaemonNotConnected(s.state.Scope)
	s.Press("id:git-pull")
	s.WaitFor(message, 3*time.Second)
	s.state.Toasts.DismissAll()
	s.WaitForGone(message, 3*time.Second)
	s.Press("id:git-merge-menu")
	s.WaitFor("id:git-rename-branch", 3*time.Second)
	s.Press("id:git-rename-branch")
	s.WaitFor("id:git-rename-branch-input", 3*time.Second)
	s.Press("id:git-rename-branch-submit")
	s.WaitFor(message, 3*time.Second)
}

// TestScriptsPaneKeepsToItsWorkspace types a variable for one workspace and then chooses the other.
func TestScriptsPaneKeepsToItsWorkspace(t *testing.T) {
	s, _ := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node { return toolPane(cx, app, state.PaneScripts) })
	s.WaitFor("id:ws-env-key-input", 3*time.Second)
	s.Type("id:ws-env-key-input", "API_URL")
	s.Type("id:ws-env-val-input", "https://staging.example")
	s.selectWorkspace("x")
	s.WaitFor("id:ws-env-key-input", 3*time.Second)
	if key, val := s.Find("id:ws-env-key-input").Text, s.Find("id:ws-env-val-input").Text; key != "" || val != "" {
		t.Errorf("the second workspace is about to get %s=%s", key, val)
	}
}

// TestReviewsStayWithTheirPullRequest opens the reviews of one pull request, whose answer comes after another branch was switched to, and those of the other.
func TestReviewsStayWithTheirPullRequest(t *testing.T) {
	s, host := startLive(t, gitPage)
	show := func(n int) {
		s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: n, Title: "Fix the login", State: "open"}})
		s.Settle()
	}
	review := func(author string) protocol.PullRequestTimelineResponse {
		return protocol.PullRequestTimelineResponse{Items: []protocol.PullRequestTimelineItem{{Kind: "review", Author: author, Body: "Looks good"}}}
	}
	host.hold(protocol.MsgPullRequestTimelineReq)
	show(7)
	s.Press("id:git-pr-reviews-btn")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgPullRequestTimelineReq) == 1 })
	show(8)
	host.release(protocol.MsgPullRequestTimelineReq, 0, review("ana"))
	s.afterAnswers(t)
	if s.Exists("text:ana") {
		t.Error("the reviews of pull request 7 are shown under pull request 8")
	}
	s.Press("id:git-pr-reviews-btn")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgPullRequestTimelineReq) == 2 })
	host.release(protocol.MsgPullRequestTimelineReq, 1, review("ben"))
	s.WaitFor("text:ben", 3*time.Second)
	show(7)
	s.Advance(time.Second)
	if s.Exists("text:ben") {
		t.Error("the reviews of pull request 8 are shown under pull request 7")
	}
}

// TestEveryFailedCheckCanBeFixed has checks that failed in the ways a forge names, none of which still runs.
func TestEveryFailedCheckCanBeFixed(t *testing.T) {
	s, _ := startLive(t, gitPage)
	for _, conclusion := range []string{"failure", "cancelled", "timed_out", "action_required", "startup_failure"} {
		pr := protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open", Checks: []protocol.CICheck{{Name: "lint", Status: "completed", Conclusion: conclusion}}}
		s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "fix", PullRequest: &pr})
		s.Settle()
		if !s.Exists("text:Checks: 1 failed") {
			t.Errorf("%s: the check is not counted as failed", conclusion)
		}
		if prompt := workspace.FailedChecksPrompt(pr); !strings.Contains(prompt, "- lint ("+conclusion+")") {
			t.Errorf("%s: the session is not told which check failed: %q", conclusion, prompt)
		}
	}
}

// TestListsOfTheForgeSayWhyTheyAreEmpty opens the reviews of a pull request and the open pull requests, which the host refuses first and then takes its time to read.
func TestListsOfTheForgeSayWhyTheyAreEmpty(t *testing.T) {
	s, host := startLive(t, gitPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open"}})
	s.Settle()
	for _, c := range []struct{ kind, button, note string }{
		{protocol.MsgPullRequestTimelineReq, "id:git-pr-reviews-btn", "id:git-pr-reviews-note"},
		{protocol.MsgForgePRListReq, "id:git-open-prs-btn", "id:git-open-prs-note"},
	} {
		s.Press(c.button)
		s.WaitUntil(3*time.Second, func() bool { return host.count(c.kind) > 0 })
		s.WaitFor(c.note, 3*time.Second)
		s.WaitUntil(3*time.Second, func() bool { return s.Exists(c.note) && s.Find(c.note).Text == "refused" })
		s.Press(c.button)
		s.WaitForGone(c.note, 3*time.Second)

		before := host.count(c.kind)
		host.hold(c.kind)
		s.Press(c.button)
		s.WaitUntil(3*time.Second, func() bool { return host.count(c.kind) > before })
		s.Settle()
		if s.Exists(c.note) {
			t.Errorf("%s says %q while the host reads the list", c.button, s.Find(c.note).Text)
		}
	}
}

// TestCheckSaysWhyItsLogIsMissing opens a failed check whose log the host cannot read.
func TestCheckSaysWhyItsLogIsMissing(t *testing.T) {
	s, _ := startLive(t, gitPage)
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open", Checks: []protocol.CICheck{{Name: "unit", Conclusion: "failure"}}}})
	s.Settle()
	s.Press("text:unit")
	s.WaitFor("id:git-check-details-dialog >> text:refused", 3*time.Second)
	if s.Exists("text:No failed job logs are available for this check") {
		t.Error("the check says that it has no logs after the host refused to read them")
	}
}
