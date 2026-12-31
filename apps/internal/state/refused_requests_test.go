package state

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What was written after a command goes back into the composer of its session when the daemon refuses the command, also when the user reads another one by then.
func TestRefusedCommandsKeepWhatWasWritten(t *testing.T) {
	for text, kind := range map[string]string{
		"/compact keep the API notes": protocol.MsgSessionCompactReq,
		"/review the error paths":     protocol.MsgReviewRunReq,
		"/goal make the tests pass":   protocol.MsgSessionGoalSetReq,
		"/deploy to staging":          protocol.MsgPluginExecCommandReq,
	} {
		t.Run(text, func(t *testing.T) {
			app, s, d := startSurfaceApp(t)
			s.SelectWorkspace("a")
			waitSurface(t, app, s, surfaceOf("a"))
			settleAnswers(app)
			s.SelectSession("session-a")
			app.Settle()
			s.Commands.Set([]protocol.SlashCommand{{Name: "deploy", Source: "plugin"}})
			d.fail("busy", kind)

			s.ComposerDraft.Set(text)
			s.SendPrompt(text)
			app.WaitUntil(5*time.Second, func() bool { return d.times(kind) == 1 && s.ComposerDraft.GetUntracked() == text })

			draft := s.Chat.SessionDraftKey("session-a")
			answerAfter(app, d, kind, func() { s.SendPrompt(text) }, func() { s.SelectWorkspace("b") })
			app.WaitUntil(5*time.Second, func() bool { return s.Chat.Draft(draft).Text == text })
			if got := s.ComposerDraft.GetUntracked(); got != "" {
				t.Fatalf("the composer of the other workspace holds %q", got)
			}
		})
	}
}

// A side chat cannot be reviewed. What to look at stays in the composer.
func TestReviewOfASideChatKeepsItsFocus(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a"}, {ID: "side", WorkspaceID: "a", SideChatOf: "session-a", ParentSessionID: "session-a"}})
	s.SelectWorkspace("a")
	s.SelectSession("side")
	app.Settle()
	s.ComposerDraft.Set("/review the error paths")
	s.SendPrompt("/review the error paths")
	if got := s.ComposerDraft.GetUntracked(); got != "/review the error paths" {
		t.Fatalf("the composer holds %q", got)
	}
}

// A failure handed to a session leaves the card, and is there again with the instruction when the message was refused.
func TestRefusedRecoveryKeepsTheFailure(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	settleAnswers(app)
	s.SelectSession("session-a")
	app.Settle()
	g := s.GitRecovery
	active := func() *GitFailure { return core.Untracked(s.Scope, g.Active) }
	ws := protocol.Workspace{ID: "a", Cwd: "/a"}
	record := func() {
		t.Helper()
		if !g.RecordFailure(ws, &protocol.CheckoutError{Code: protocol.CheckoutErrCommitHookFailed, Message: "Commit hook failed", Output: "lint"}, "feat: add it", "") {
			t.Fatal("the failure was not kept")
		}
		g.SetInstruction("leave the API alone")
	}
	send := func(leave func()) {
		t.Helper()
		answerAfter(app, d, protocol.MsgSendSessionMsgReq, func() {
			g.Send()
			if f, text := active(), core.Untracked(s.Scope, g.Instruction); f != nil || text != "" {
				t.Fatalf("while the message is on its way the card shows %+v and %q", f, text)
			}
		}, leave)
	}

	d.fail("busy", protocol.MsgSendSessionMsgReq)
	record()
	send(func() {})
	app.WaitUntil(5*time.Second, func() bool { f := active(); return f != nil && f.CommitMessage == "feat: add it" })
	if got := core.Untracked(s.Scope, g.Instruction); got != "leave the API alone" {
		t.Fatalf("after the refusal the instruction is %q", got)
	}

	// A commit that went through meanwhile settles it.
	send(func() { g.BeginCheckoutOp(ws)() })
	if f := active(); f != nil {
		t.Fatalf("the failure of before a later commit is back: %+v", f)
	}

	// The instruction does not turn up in the card of another workspace, and the failure stays with its own.
	record()
	send(func() { s.SelectWorkspace("b") })
	if f, text := active(), core.Untracked(s.Scope, g.Instruction); f != nil || text != "" {
		t.Fatalf("the other workspace shows %+v and %q", f, text)
	}
	s.SelectWorkspace("a")
	app.Settle()
	if active() == nil {
		t.Fatal("the failure is gone from its workspace")
	}

	d.fail("", protocol.MsgSendSessionMsgReq)
	s.SelectSession("session-a")
	app.Settle()
	g.SetInstruction("")
	send(func() {})
	if f := active(); f != nil {
		t.Fatalf("after the session got the message the card shows %+v", f)
	}
}

// What the user writes and chooses in the card of one workspace is not in the card of another one, and a failure there does not take it away.
func TestRecoveryTextStaysWithItsWorkspace(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a"}, {ID: "session-b", WorkspaceID: "b"}})
	g := s.GitRecovery
	fail := func(id string) {
		t.Helper()
		if !g.RecordFailure(protocol.Workspace{ID: id, Cwd: "/" + id}, &protocol.CheckoutError{Code: protocol.CheckoutErrCommitHookFailed, Message: "Commit hook failed"}, "", "") {
			t.Fatal("the failure was not kept")
		}
	}
	s.SelectWorkspace("a")
	app.Settle()
	s.SelectSession("session-a")
	fail("a")
	g.SetInstruction("only for a")
	g.SetTarget(GitRecoveryNewSession)
	fail("b")
	if got := core.Untracked(s.Scope, g.Instruction); got != "only for a" {
		t.Errorf("a failure in b left %q in the card of a", got)
	}
	s.SelectWorkspace("b")
	app.Settle()
	s.SelectSession("session-b")
	app.Settle()
	if got := core.Untracked(s.Scope, g.Instruction); got != "" {
		t.Errorf("the card of b shows %q", got)
	}
	if got := core.Untracked(s.Scope, g.EffectiveTarget); got != "session-b" {
		t.Errorf("the card of b sends to %q", got)
	}
	s.SelectWorkspace("a")
	app.Settle()
	if got := core.Untracked(s.Scope, g.Instruction); got != "only for a" {
		t.Errorf("back at a the card shows %q", got)
	}
}

// The places picked on a page stay picked while another message waits for its files, and go into the composer with their notes and pictures when the daemon refuses them.
func TestRefusedPicksKeepTheirNotes(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	settleAnswers(app)
	s.SelectSession("session-a")
	app.Settle()
	s.NoteBrowserPick(s.AddBrowserPick(BrowserElementPick{Selector: "#save", Tag: "button", ScreenshotData: "aGk="}), "make it larger")
	key := s.Chat.SessionDraftKey("session-a")
	s.Chat.setHeld(key, &HeldMessage{ComposerDraftEntry: ComposerDraftEntry{Text: "fix this layout"}})
	if s.SendBrowserPicks() || len(s.BrowserSelectedPicks.GetUntracked()) != 1 || len(s.PendingAttachments.GetUntracked()) != 0 {
		t.Fatalf("behind a message that waits %d picks and %d attachments are left", len(s.BrowserSelectedPicks.GetUntracked()), len(s.PendingAttachments.GetUntracked()))
	}
	s.Chat.setHeld(key, nil)

	d.fail("busy", protocol.MsgSendSessionMsgReq)
	if !s.SendBrowserPicks() {
		t.Fatal("nothing went out")
	}
	app.WaitUntil(5*time.Second, func() bool {
		return strings.Contains(s.ComposerDraft.GetUntracked(), "Requested change: make it larger") && len(s.PendingAttachments.GetUntracked()) == 1
	})
}
