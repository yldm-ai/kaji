//go:build !js

package workspace

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// leavable is a pane that another one can take the place of, as a tab does.
func leavable(kind state.PaneKind, away **core.Signal[bool]) func(*core.Scope, *state.AppState) core.Node {
	return func(cx *core.Scope, app *state.AppState) core.Node {
		*away = core.NewSignal(cx, false)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.Show{When: (*away).Get, Then: func(*core.Scope) core.Node { return core.Text{Content: "Another pane"} }, Else: func(cx *core.Scope) core.Node {
				if kind == state.PaneSideChat {
					return sideChatPane(cx, app)
				}
				return toolPane(cx, app, kind)
			}},
			ui.Toasts{Toaster: app.Toasts},
		}}
	}
}

func (s liveScene) leaveAndReturn(away *core.Signal[bool]) {
	away.Set(true)
	s.WaitFor("text:Another pane", 3*time.Second)
	away.Set(false)
	s.WaitForGone("text:Another pane", 3*time.Second)
	s.Settle()
}

func (s liveScene) reads(t *testing.T, when, field, want string) {
	t.Helper()
	s.WaitFor("id:"+field, 3*time.Second)
	if got := s.Find("id:" + field).Text; got != want {
		t.Errorf("%s, %s reads %q, want %q", when, field, got, want)
	}
}

func openPullRequest(host *recordingHost) *protocol.CheckoutStatus {
	line := func(id, thread string, n int) protocol.PRTimelineItem {
		return protocol.PRTimelineItem{ID: id, Kind: "review_comment", Author: "mira", Body: "Why " + thread + "?", ThreadID: thread, Path: "main.go", Line: n}
	}
	host.answer(protocol.MsgForgePRTimelineReq, protocol.PRTimeline{Number: 7, Items: []protocol.PRTimelineItem{line("c1", "one", 3), line("c2", "two", 9)}})
	return &protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix the login", State: "open"}}
}

// A review note stays in its field until the host has it, and is written once when the first answer got lost.
func TestReviewNoteStaysUntilTheHostHasIt(t *testing.T) {
	var away *core.Signal[bool]
	file := protocol.CheckoutDiffFile{Path: "main.go", Status: "modified", OldContent: "one\ntwo\n", NewContent: "one\nTWO\n"}
	// The pane asks for its changes as soon as it shows.
	s, host := startLive(t, leavable(state.PaneDiff, &away), func(h *recordingHost) {
		h.answer(protocol.MsgCheckoutDiffSubscribeReq, protocol.CheckoutDiffSubscribeResponse{SubscriptionID: "live", Diff: protocol.CheckoutDiffResponse{Files: []protocol.CheckoutDiffFile{file}}})
		h.hold(protocol.MsgReviewNoteUpsertReq)
	})
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	s.WaitUntil(3*time.Second, func() bool { return len(s.state.DiffFiles.GetUntracked()) == 1 })
	s.Settle()
	s.Key("c")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	s.Type("id:diff-comment-input", "Say why")
	s.Press("id:diff-comment-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgReviewNoteUpsertReq) == 1 })
	host.refuse(protocol.MsgReviewNoteUpsertReq, 0)
	s.WaitFor("text:"+lateRefusal, 3*time.Second)
	s.Settle()
	if !s.Exists("id:diff-comment-input") {
		t.Fatal("the note is gone although the host refused it")
	}
	s.leaveAndReturn(away)
	s.reads(t, "after the host refused the note", "diff-comment-input", "Say why")

	s.Press("id:diff-comment-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgReviewNoteUpsertReq) == 2 })
	host.release(protocol.MsgReviewNoteUpsertReq, 1, protocol.ReviewNotesUpdate{WorkspaceID: "w"})
	s.WaitForGone("id:diff-comment-input", 3*time.Second)
	checkReviewSaves(t, host, file.Path, file.Path)
}

// The key c opens a note on a deleted file too, whose lines are all on the old side.
func TestNoteKeyWritesOnADeletedFile(t *testing.T) {
	file := protocol.CheckoutDiffFile{Path: "main.go", Status: "deleted", OldContent: "one\ntwo\n"}
	var away *core.Signal[bool]
	s, host := startLive(t, leavable(state.PaneDiff, &away), func(h *recordingHost) {
		h.answer(protocol.MsgCheckoutDiffSubscribeReq, protocol.CheckoutDiffSubscribeResponse{SubscriptionID: "live", Diff: protocol.CheckoutDiffResponse{Files: []protocol.CheckoutDiffFile{file}}})
	})
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	s.WaitUntil(3*time.Second, func() bool { return len(s.state.DiffFiles.GetUntracked()) == 1 })
	s.Settle()
	s.Key("c")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	s.Type("id:diff-comment-input", "Still used")
	s.Press("id:diff-comment-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgReviewNoteUpsertReq) == 1 })
	var req protocol.ReviewNoteUpsertRequest
	host.mu.Lock()
	raw := host.calls[protocol.MsgReviewNoteUpsertReq][0]
	host.mu.Unlock()
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Notes) != 1 || !req.Notes[0].OnOldSide() || req.Notes[0].AnchorText == "" {
		t.Errorf("saved %+v", req.Notes)
	}
}

func checkReviewSaves(t *testing.T, host *recordingHost, original, destination string) {
	t.Helper()
	host.mu.Lock()
	defer host.mu.Unlock()
	calls := host.calls[protocol.MsgReviewNoteUpsertReq]
	var sent [2]protocol.ReviewNoteUpsertRequest
	if len(calls) != len(sent) {
		t.Fatalf("got %d saves, want two", len(calls))
	}
	for i, raw := range calls {
		if err := json.Unmarshal(raw, &sent[i]); err != nil || len(sent[i].Notes) != 1 {
			t.Fatalf("invalid save %d: %s (%v)", i, raw, err)
		}
	}
	if a, b := sent[0].Notes[0], sent[1].Notes[0]; a.ID == "" || a.ID != b.ID || a.File != original || b.File != destination || b.Body != "Say why" {
		t.Errorf("the host was asked to save %+v and then %+v", a, b)
	}
}

// Each review thread keeps the reply being written to it: beside a reply to another thread, when one could not be posted, and while another pane shows.
func TestThreadRepliesStayApart(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, leavable(state.PaneDiff, &away))
	s.state.ActiveNav.Set(state.NavWorkspace)
	s.state.ActivePane.Set(state.PaneDiff)
	s.state.CheckoutStatus.Set(openPullRequest(host))
	s.WaitFor("id:btn-pr-thread-reply-two", 5*time.Second)
	host.hold(protocol.MsgForgePRThreadReplyReq)
	s.Press("id:btn-pr-thread-reply-one")
	s.WaitFor("id:pr-thread-reply-input-one", 3*time.Second)
	s.Type("id:pr-thread-reply-input-one", "Because of the cache")
	s.Press("id:btn-pr-thread-reply-two")
	s.WaitFor("id:pr-thread-reply-input-two", 3*time.Second)
	s.Type("id:pr-thread-reply-input-two", "Good point")
	s.reads(t, "beside a second reply", "pr-thread-reply-input-one", "Because of the cache")
	s.leaveAndReturn(away)
	s.reads(t, "back on the pane", "pr-thread-reply-input-one", "Because of the cache")
	s.reads(t, "back on the pane", "pr-thread-reply-input-two", "Good point")

	s.Press("id:btn-pr-thread-send-one")
	s.WaitForGone("id:pr-thread-reply-input-one", 3*time.Second)
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgForgePRThreadReplyReq) == 1 })
	host.refuse(protocol.MsgForgePRThreadReplyReq, 0)
	s.reads(t, "after the forge refused it", "pr-thread-reply-input-one", "Because of the cache")
	s.reads(t, "after the other reply was refused", "pr-thread-reply-input-two", "Good point")
}

// The title, the text and the draft mark of a new pull request, and a review being written, wait while another pane shows.
func TestPullRequestTextsStayWithTheirCheckout(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, leavable(state.PaneGit, &away))
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-title", 3*time.Second)
	s.Type("id:git-pr-title", "Fix the login")
	s.Type("id:git-pr-body", "It failed after an hour.")
	const draft = `role:checkbox >> nth=0`
	s.Press(draft)
	s.leaveAndReturn(away)
	s.reads(t, "back on the pane", "git-pr-title", "Fix the login")
	s.reads(t, "back on the pane", "git-pr-body", "It failed after an hour.")
	if !s.Find(draft).Props.Checked {
		t.Error("the pull request is no longer a draft")
	}

	s.state.Ship.PRFormOpen.Set(false)
	s.state.CheckoutStatus.Set(openPullRequest(host))
	s.WaitFor("id:btn-git-pr-activity", 3*time.Second)
	s.Press("id:btn-git-pr-activity")
	s.WaitFor("id:btn-pr-review", 3*time.Second)
	s.Press("id:btn-pr-review")
	s.WaitFor("id:pr-review-body", 3*time.Second)
	s.Type("id:pr-review-body", "Please add a test.")
	s.leaveAndReturn(away)
	s.Press("id:btn-git-pr-activity")
	s.reads(t, "back on the pane", "pr-review-body", "Please add a test.")
}

// TestActivityShowsWhatWasEdited has the author of a comment change it while the activity of the pull request is open.
func TestActivityShowsWhatWasEdited(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, leavable(state.PaneGit, &away))
	status := openPullRequest(host)
	says := func(body string) {
		host.answer(protocol.MsgForgePRTimelineReq, protocol.PRTimeline{Number: 7, Items: []protocol.PRTimelineItem{{ID: "c1", Kind: "comment", Author: "mira", Body: body}}})
	}
	says("Looks god")
	s.state.CheckoutStatus.Set(status)
	s.Settle()
	s.state.ReviewNotes.ReloadPR()
	s.WaitFor("id:btn-git-pr-activity", 3*time.Second)
	s.Press("id:btn-git-pr-activity")
	s.WaitFor("text:Looks god", 3*time.Second)
	says("Looks good")
	s.state.ReviewNotes.ReloadPR()
	s.WaitFor("text:Looks good", 3*time.Second)
}

// TestAReviewWrittenWhileOneIsSentStays goes on writing before the forge has the review.
func TestAReviewWrittenWhileOneIsSentStays(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, leavable(state.PaneGit, &away))
	s.state.CheckoutStatus.Set(openPullRequest(host))
	s.WaitFor("id:btn-git-pr-activity", 3*time.Second)
	s.Press("id:btn-git-pr-activity")
	s.WaitFor("id:btn-pr-review", 3*time.Second)
	s.Press("id:btn-pr-review")
	s.WaitFor("id:pr-review-body", 3*time.Second)
	host.hold(protocol.MsgForgePRReviewSubmitReq)
	send := func(n int) {
		t.Helper()
		s.Press("id:btn-pr-review-submit")
		s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgForgePRReviewSubmitReq) == n })
	}
	s.Type("id:pr-review-body", "Please add a test.")
	send(1)
	s.Type("id:pr-review-body", " And a note.")
	host.release(protocol.MsgForgePRReviewSubmitReq, 0, nil)
	s.WaitFor("text:Review submitted", 3*time.Second)
	s.Settle()
	s.reads(t, "after the first review was sent", "pr-review-body", "Please add a test. And a note.")
	send(2)
	host.release(protocol.MsgForgePRReviewSubmitReq, 1, nil)
	s.WaitForGone("id:pr-review-body", 3*time.Second)
}

// What is written to a side chat waits while another side chat, or none, is open, and comes back to its own side chat when it was not sent.
func TestSideChatTextsStayApart(t *testing.T) {
	var away *core.Signal[bool]
	s, host := startLive(t, leavable(state.PaneSideChat, &away))
	s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "main", WorkspaceID: "w"}, {ID: "one", WorkspaceID: "w", SideChatOf: "main", LastUserText: "a"}, {ID: "two", WorkspaceID: "w", SideChatOf: "main", LastUserText: "b"}})
	open := func(id string) {
		s.state.OpenSideChat(id)
		s.Settle()
	}
	const field = "side-chat-composer-input"
	open("one")
	s.Type("id:"+field, "What about the cache?")
	open("two")
	s.reads(t, "in another side chat", field, "")
	s.leaveAndReturn(away)
	open("one")
	s.reads(t, "back in the first side chat", field, "What about the cache?")

	host.hold(protocol.MsgSendSessionMsgReq)
	s.Press("label:Send")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSendSessionMsgReq) == 1 })
	open("two")
	host.refuse(protocol.MsgSendSessionMsgReq, 0)
	s.WaitFor("text:"+lateRefusal, 3*time.Second)
	s.Settle()
	s.reads(t, "after a refusal in the first side chat", field, "")
	open("one")
	s.reads(t, "after its message was refused", field, "What about the cache?")
}

// TestRefusedVariableGoesBackToItsWorkspace has the host refuse a variable after the user has chosen the other workspace.
func TestRefusedVariableGoesBackToItsWorkspace(t *testing.T) {
	const name, value = "id:ws-env-key-input", "id:ws-env-val-input"
	s, host := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, app, state.PaneScripts), ui.Toasts{Toaster: app.Toasts}}}
	})
	host.answer(protocol.MsgWorkspaceEnvGetReq, protocol.WorkspaceEnvResponse{})
	host.hold(protocol.MsgWorkspaceEnvSetReq)
	s.WaitFor(name, 3*time.Second)
	s.Type(name, "API_URL")
	s.Type(value, "https://staging.example")
	s.Press("id:btn-ws-env-add")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgWorkspaceEnvSetReq) == 1 })
	s.selectWorkspace("x")
	host.refuse(protocol.MsgWorkspaceEnvSetReq, 0)
	s.WaitFor("text:"+lateRefusal, 3*time.Second)
	s.Settle()
	if key, val := s.Find(name).Text, s.Find(value).Text; key != "" || val != "" {
		t.Errorf("the second workspace is about to get %s=%s", key, val)
	}
	s.selectWorkspace("w")
	if key, val := s.Find(name).Text, s.Find(value).Text; key != "API_URL" || val != "https://staging.example" {
		t.Errorf("back in the workspace of the refused variable the fields read %q and %q", key, val)
	}
}

// TestSuggestedPullRequestTextKeepsWhatWasTyped types a title while the model is still writing one.
func TestSuggestedPullRequestTextKeepsWhatWasTyped(t *testing.T) {
	s, host := startLive(t, gitPage)
	host.hold(protocol.MsgMetadataPullRequestReq)
	s.state.Ship.PRFormOpen.Set(true)
	s.WaitFor("id:git-pr-generate", 3*time.Second)
	s.Press("id:git-pr-generate")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgMetadataPullRequestReq) == 1 })
	s.Type("id:git-pr-title", "Fix the login")
	host.release(protocol.MsgMetadataPullRequestReq, 0, protocol.MetadataPullRequestResponse{Title: "Update files", Body: "Changes the session check."})
	s.WaitUntil(3*time.Second, func() bool { return s.Find("id:git-pr-body").Text == "Changes the session check." })
	if got := s.Find("id:git-pr-title").Text; got != "Fix the login" {
		t.Errorf("the title typed meanwhile became %q", got)
	}
}

func TestReviewNoteMovesWhileSaving(t *testing.T) {
	var away *core.Signal[bool]
	file := protocol.CheckoutDiffFile{Path: "main.go", Status: "modified", OldContent: "one\ntwo\n", NewContent: "one\nTWO\n"}
	other := file
	other.Path = "other.go"
	s, host := startLive(t, leavable(state.PaneDiff, &away), func(h *recordingHost) {
		h.answer(protocol.MsgCheckoutDiffSubscribeReq, protocol.CheckoutDiffSubscribeResponse{SubscriptionID: "live", Diff: protocol.CheckoutDiffResponse{Files: []protocol.CheckoutDiffFile{file, other}}})
		h.hold(protocol.MsgReviewNoteUpsertReq)
	})
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	s.WaitUntil(3*time.Second, func() bool { return len(s.state.DiffFiles.GetUntracked()) == 2 })
	s.Settle()
	s.Key("c")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	s.Type("id:diff-comment-input", "Say why")
	s.Press("id:diff-comment-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgReviewNoteUpsertReq) == 1 })
	s.Post(func() { s.state.SelectedDiffPath.Set(other.Path) })
	s.Settle()
	s.Press("id:btn-diff-add-comment")
	s.Settle()
	if d, _ := s.state.ReviewNotes.Draft(); !d.Saving {
		t.Error("moving the draft released the first save")
	}
	host.release(protocol.MsgReviewNoteUpsertReq, 0, protocol.ReviewNotesUpdate{WorkspaceID: "w"})
	s.WaitUntil(3*time.Second, func() bool { d, _ := s.state.ReviewNotes.Draft(); return !d.Saving })
	d, ok := s.state.ReviewNotes.Draft()
	if !ok || d.Note.File != "other.go" || d.Note.Body != "Say why" {
		t.Fatalf("reply for the original location cleared the new one: %+v", d)
	}
	s.Press("id:diff-comment-save")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgReviewNoteUpsertReq) == 2 })
	host.release(protocol.MsgReviewNoteUpsertReq, 1, protocol.ReviewNotesUpdate{WorkspaceID: "w"})
	s.WaitForGone("id:diff-comment-input", 3*time.Second)
	checkReviewSaves(t, host, file.Path, other.Path)
}
