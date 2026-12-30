//go:build !js

package thread

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneRepliesWaitWithTheirThread writes a reply to one thread, looks at another, leaves the page and comes back, and has the host refuse the reply while the other thread is open.
func TestPhoneRepliesWaitWithTheirThread(t *testing.T) {
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, true)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return changesPage(cx, app) }}
	})
	said := func(id, text string) protocol.PRTimelineItem {
		return protocol.PRTimelineItem{ID: "c-" + id, Kind: "review_comment", ThreadID: id, Author: "ann", Path: "a.go", Line: 2, Body: text, CreatedAt: time.Now()}
	}
	host.answer(protocol.MsgForgePRTimelineReq, protocol.PRTimeline{Number: 7, Items: []protocol.PRTimelineItem{said("one", "Why two?"), said("two", "Say more")}})
	s.state.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", PullRequest: &protocol.PullRequestInfo{Number: 7}})
	s.state.ReviewNotes.ReloadPR()
	s.WaitUntil(5*time.Second, func() bool { return len(core.Untracked(s.state.Scope, s.state.ReviewNotes.Threads)) == 2 })
	s.showFiles("a.go", goFile("a.go"))

	const field = "id:pr-thread-reply-input"
	open := func(id string) {
		t.Helper()
		s.openMenu()
		s.Press("id:diff-all-comments")
		s.WaitFor("id:review-comment-"+id, 3*time.Second)
		s.Settle()
		s.Press("id:review-comment-" + id)
		s.WaitFor(field, 3*time.Second)
		s.Settle()
	}
	closeSheet := func() {
		s.Back()
		s.WaitForGone(field, 3*time.Second)
		s.Settle()
	}
	reads := func(when, want string) {
		t.Helper()
		if got := s.Find(field).Text; got != want {
			t.Errorf("%s the reply reads %q, want %q", when, got, want)
		}
	}
	open("one")
	s.Type(field, "Because one is read first")
	closeSheet()
	open("two")
	reads("in the other thread", "")
	closeSheet()
	open("one")
	reads("back in its thread", "Because one is read first")
	closeSheet()
	shown.Set(false)
	s.Settle()
	shown.Set(true)
	s.Settle()
	open("one")
	reads("back on the page", "Because one is read first")
	if t.Failed() {
		return
	}

	refuse := make(chan struct{})
	host.answer(protocol.MsgForgePRThreadReplyReq, func(json.RawMessage) any {
		<-refuse
		return nil
	})
	s.Press("id:btn-pr-thread-send")
	s.Settle()
	reads("while it is sent", "")
	closeSheet()
	open("two")
	close(refuse)
	s.WaitUntil(5*time.Second, func() bool {
		return !core.Untracked(s.state.Scope, func() bool { return s.state.ReviewNotes.ThreadPending("one") })
	})
	s.Settle()
	reads("after the refusal the other thread's", "")
	closeSheet()
	open("one")
	reads("after the refusal", "Because one is read first")
}

// TestPhoneShowsBothSidesOfTheIndex has a file with staged and unstaged changes, each of which the page can show and act on.
func TestPhoneShowsBothSidesOfTheIndex(t *testing.T) {
	var c *phoneChanges
	s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		c = newPhoneChanges(cx, app)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{c.render(cx)}}
	})
	staged, rest := goFile("b.go"), goFile("b.go")
	staged.Staged, staged.NewContent = true, "one\nstaged\nthree\n"
	rest.OldContent, rest.NewContent = staged.NewContent, "one\nrest\nthree\n"
	s.showFiles("a.go", goFile("a.go"), staged, rest, goFile("c.go"))
	is := func(when string, want protocol.CheckoutDiffFile) {
		t.Helper()
		s.Settle()
		if got := c.file.GetUntracked(); got != want {
			t.Fatalf("%s the page shows %s, staged %v, with %q; want %s, staged %v", when, got.Path, got.Staged, got.NewContent, want.Path, want.Staged)
		}
	}
	for i, step := range []struct {
		by   int
		want protocol.CheckoutDiffFile
	}{{1, staged}, {1, rest}, {1, goFile("c.go")}, {-1, rest}, {-1, staged}, {-1, goFile("a.go")}} {
		s.Post(func() { c.step(step.by) })
		is("after swipe "+string(rune('1'+i)), step.want)
	}

	s.Press("id:diff-files")
	s.WaitFor("id:diff-list-b.go >> nth=1", 3*time.Second)
	s.Settle()
	s.Press("id:diff-list-b.go >> nth=1")
	is("chosen from the list", rest)
	s.openMenu()
	if !s.Exists("id:diff-file-stage") || !s.Exists("id:diff-file-discard") || s.Exists("id:diff-file-unstage") {
		t.Error("the menu of the changes that are not staged is not about them")
	}
	s.Press("id:btn-diff-add-comment")
	s.WaitFor("id:diff-comment-input", 3*time.Second)
	if d, _ := s.state.ReviewNotes.Draft(); d.Note.AnchorText != "rest" {
		t.Errorf("the comment stands on %q", d.Note.AnchorText)
	}
}

// TestPhoneCommitWaitsForTheConnection loses the connection while a commit is read: the page waits for the host, without an error.
func TestPhoneCommitWaitsForTheConnection(t *testing.T) {
	var shown *core.Signal[bool]
	const sha = "0123456789abcdef"
	s, host := startLive(t, nil, pushed(func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return commitPage(cx, app, sha) }}
	}))
	online := func(status string) {
		s.Post(func() {
			*s.conn = status
			s.state.ConnStatus.Set(status)
		})
		s.Settle()
	}
	const kind = protocol.MsgCheckoutCommitDiffReq
	host.hold(kind)
	shown.Set(true)
	s.WaitUntil(5*time.Second, func() bool { return host.count(kind) == 1 })
	online("reconnecting")
	time.Sleep(200 * time.Millisecond)
	s.Settle()
	for _, text := range s.Query("text:/context/") {
		if strings.Contains(text.Text, "context") {
			t.Errorf("the page says %q", text.Text)
		}
	}
	online("connected")
	s.WaitUntil(5*time.Second, func() bool { return host.count(kind) == 2 })
	// Another connection takes the place of that one while the app shows connected all along.
	s.Post(func() { s.state.ConnGen.Update(func(n uint64) uint64 { return n + 1 }) })
	s.WaitUntil(5*time.Second, func() bool { return host.count(kind) == 3 })
	host.release(kind, 2, protocol.CommitDiffResponse{Sha: sha, Subject: "Read once", Patch: goFile("a.go").Patch})
	s.WaitFor("text:Read once", 5*time.Second)
}

// TestPhoneSaysOnceThatAFolderIsGone has the folder on screen deleted while a session goes on changing files.
func TestPhoneSaysOnceThatAFolderIsGone(t *testing.T) {
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, pushed(func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return phoneFilesPage(cx, app) }}, phone.Toasts(app)}}
	}))
	var gone atomic.Bool
	host.answer(protocol.MsgFileListReq, func(data json.RawMessage) any {
		var req struct{ Path string }
		_ = json.Unmarshal(data, &req)
		switch {
		case req.Path == "":
			return []protocol.FileEntry{{Name: "docs", Path: "docs", IsDir: true}}
		case gone.Load():
			return nil
		}
		return []protocol.FileEntry{{Name: "a.md", Path: "docs/a.md"}}
	})
	shown.Set(true)
	s.WaitFor("id:explorer-entry-docs", 5*time.Second)
	s.Press("id:explorer-entry-docs")
	s.WaitFor("id:explorer-entry-a.md", 5*time.Second)
	s.Settle()

	refresh := func() {
		t.Helper()
		asked := host.count(protocol.MsgFileListReq)
		s.Post(func() { s.state.WorkspaceFiles.Set([]protocol.FileEntry{{Name: "x", Path: "x"}}) })
		s.WaitUntil(5*time.Second, func() bool { return host.count(protocol.MsgFileListReq) > asked })
		time.Sleep(100 * time.Millisecond)
		s.Settle()
	}
	const toast = "text:refused"
	// What the host refused while the app started is told too.
	s.Advance(time.Minute)
	s.WaitForGone(toast, 5*time.Second)
	gone.Store(true)
	refresh()
	s.WaitFor(toast, 5*time.Second)
	s.Advance(time.Minute)
	s.WaitForGone(toast, 5*time.Second)
	refresh()
	if s.Exists(toast) {
		t.Error("the next change of any file says again that the folder cannot be read")
	}
	gone.Store(false)
	refresh()
	gone.Store(true)
	refresh()
	if !s.Exists(toast) {
		t.Error("a folder that was read again and is gone says nothing")
	}
}
