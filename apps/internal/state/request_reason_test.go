package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// typedAtARequest is a running session whose message box the test writes in and sends from, with the requests it waits on.
type typedAtARequest struct {
	*nsgotest.App
	s        *AppState
	d        *surfaceDaemon
	sequence int64
}

func startTypedAtARequest(t *testing.T) *typedAtARequest {
	app, s, d := startSurfaceApp(t)
	// A refused answer brings its request back in front of the next one.
	d.reply(protocol.MsgPermissionRespReq, struct{}{})
	d.reply(protocol.MsgSessionQuestionAnswerReq, struct{}{})
	s.ConnStatus.Set("connected") // no answer goes out before
	s.SelectedWorkspaceID.Set("a")
	s.SelectedSessionID.Set("session-a")
	app.Settle()
	x := &typedAtARequest{App: app, s: s, d: d, sequence: 100}
	x.waits()
	return x
}

func (x *typedAtARequest) waits(permissions ...string) {
	x.asks(nil, permissions...)
}

func (x *typedAtARequest) asks(questions []protocol.SessionQuestionRequest, permissions ...string) {
	x.sequence++
	a := protocol.SessionSnapshot{ID: "session-a", WorkspaceID: "a", Status: protocol.SessionStatusRunning, Sequence: x.sequence, PendingQuestions: questions}
	for i, id := range permissions {
		a.PendingPermissions = append(a.PendingPermissions, protocol.SessionPermissionRequest{ID: id, SessionID: a.ID, ToolName: "Bash", Command: "rm -rf build", CreatedAt: time.Unix(int64(i), 0)})
	}
	x.s.Sessions.Set([]protocol.SessionSnapshot{a})
	x.Settle()
}

// press is Return in the message box.
func (x *typedAtARequest) press() {
	if draft := x.s.ComposerDraft.GetUntracked(); !x.s.Slot.DenyWithReason(draft) {
		x.s.SendPrompt(draft)
	}
	x.Settle()
}

func (x *typedAtARequest) went(t *testing.T, when string, messages, answers int) {
	t.Helper()
	x.WaitUntil(5*time.Second, func() bool {
		return x.d.times(protocol.MsgSendSessionMsgReq)+x.d.times(protocol.MsgPermissionRespReq)+x.d.times(protocol.MsgSessionQuestionAnswerReq) >= messages+answers
	})
	x.Settle()
	if m, a := x.d.times(protocol.MsgSendSessionMsgReq), x.d.times(protocol.MsgPermissionRespReq)+x.d.times(protocol.MsgSessionQuestionAnswerReq); m != messages || a != answers {
		t.Fatalf("%s: %d messages went and %d requests were answered, want %d and %d", when, m, a, messages, answers)
	}
}

// A request that comes while the user writes never takes the Return behind their sentence: the text goes as the message and the request waits.
func TestAMessageDoesNotDenyARequestThatCameWhileItWasWritten(t *testing.T) {
	x := startTypedAtARequest(t)
	x.s.UpdateComposerDraft("fix the te")
	x.waits("p1")
	x.Advance(5 * time.Second)
	x.s.UpdateComposerDraft("fix the tests")
	x.press()
	x.went(t, "the request came in the middle of the sentence", 1, 0)

	x.waits()
	x.waits("p2")
	x.s.UpdateComposerDraft("a")
	x.Advance(5 * time.Second)
	x.s.UpdateComposerDraft("and lint")
	x.press()
	x.went(t, "the request came just before the first letter", 2, 0)
}

// Text written with the request in view is the reason to deny it, and only it.
func TestTextWrittenAtARequestDeniesIt(t *testing.T) {
	x := startTypedAtARequest(t)
	x.waits("p1", "p2")
	x.Advance(2 * time.Second)
	x.s.UpdateComposerDraft("use make clean")
	// Somebody answered it on another device, so another request stands in its place.
	x.waits("p2")
	x.Advance(2 * time.Second)
	x.press()
	x.went(t, "the request the text was for is gone", 1, 0)
	if got := x.s.ComposerDraft.GetUntracked(); got != "" {
		t.Fatalf("the message box still holds %q", got)
	}
	x.waits("p2")
	x.Advance(2 * time.Second)
	x.s.UpdateComposerDraft("use make clean")
	x.press()
	x.went(t, "the text was written at the request", 1, 1)

	// They thought better of it, and the box got a text that is not about the request.
	x.waits("p3")
	x.Advance(2 * time.Second)
	x.s.UpdateComposerDraft("no")
	x.s.UpdateComposerDraft("")
	x.s.ComposerDraft.Set("a message taken back from the queue")
	x.press()
	x.went(t, "the app put the text there", 2, 1)
}

// A quick reply chosen at a request is a message: "OK, go ahead" never denies what it was meant to allow.
func TestAChosenReplyDoesNotDenyTheRequest(t *testing.T) {
	x := startTypedAtARequest(t)
	x.waits("p1")
	x.Advance(2 * time.Second)
	x.s.PutComposerDraft("OK, go ahead")
	x.press()
	x.went(t, "a quick reply was chosen", 1, 0)

	x.s.UpdateComposerDraft("no, use make clean")
	x.s.PutComposerDraft("Continue")
	x.press()
	x.went(t, "a quick reply took the place of the reason", 2, 0)
}

// A saved prompt put into the empty box at a request is a message too, while one put into a reason the user writes belongs to it.
func TestAnInsertedPromptDoesNotDenyTheRequest(t *testing.T) {
	x := startTypedAtARequest(t)
	x.waits("p1")
	x.Advance(2 * time.Second)
	key := x.s.Chat.ActiveDraftKey()
	x.s.Prompts.insertText(key, -1, "Run the tests and fix what fails")
	x.press()
	x.went(t, "a saved prompt was inserted", 1, 0)

	x.waits("p1")
	x.Advance(2 * time.Second)
	x.s.UpdateComposerDraft("no, do this instead:")
	x.s.Prompts.insertText(key, -1, "Run the tests and fix what fails")
	x.press()
	x.went(t, "the prompt was inserted into the reason", 1, 1)
}

// What the user says is held against the request on show when they began to speak.
func TestAHeldTalkDoesNotDenyARequestThatCameMeanwhile(t *testing.T) {
	x := startTypedAtARequest(t)
	x.s.newDictationDraft()
	x.waits("p1")
	x.Advance(5 * time.Second)
	x.s.AppendDictated("run the linter too")
	x.press()
	x.went(t, "the request came while they spoke", 1, 0)

	x.waits("p1")
	x.Advance(5 * time.Second)
	x.s.newDictationDraft()
	x.Advance(5 * time.Second)
	x.s.AppendDictated("use make clean")
	x.press()
	x.went(t, "they spoke with the request in view", 1, 1)
}

// A key that answers a card in the slot, pressed twice or held down, does not answer the card that takes its place.
func TestAKeyDoesNotAnswerACardThatJustCame(t *testing.T) {
	x := startTypedAtARequest(t)
	x.waits("p1", "p2")
	x.Advance(time.Second)
	x.s.Slot.Approve(false)
	x.waits("p2")
	for range 20 {
		x.s.Slot.Approve(false)
		x.s.Slot.Primary()
		x.Advance(100 * time.Millisecond)
	}
	x.went(t, "the key was held down", 0, 1)
	x.Advance(time.Second)
	x.s.Slot.Approve(false)
	x.went(t, "the key was pressed again", 0, 2)

	x.asks([]protocol.SessionQuestionRequest{{ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}}}}})
	x.s.Slot.Option(1)
	x.went(t, "a number was pressed as the question came", 0, 2)
	x.Advance(time.Second)
	x.s.UpdateComposerDraft("use make clean")
	x.press()
	x.went(t, "a message was written at a question", 1, 2)
	x.s.Slot.Option(1)
	x.went(t, "the option was chosen", 1, 3)
}
