package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A side chat about a selection opens with it quoted in its field, once, and sends nothing by itself.
func TestASideChatOpensWithTheSelectionQuoted(t *testing.T) {
	s, d, q := newResendTest(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer{}, nil)
	s.SideChatID, s.SplitPane, s.ActivePane = core.NewSignal(s.Scope, ""), core.NewSignal(s.Scope, PaneKind("")), core.NewSignal(s.Scope, PaneChat)
	s.AskAboutInSideChat(" The cache is cold.\nWarm it first. ")
	var create protocol.SideChatCreateRequest
	sm := d.request(t, protocol.MsgSessionSideChatCreateReq, &create)
	if create.ParentSessionID != "se-1" || create.Prompt != "" {
		t.Fatalf("asks for %+v", create)
	}
	d.answerWith(sm, protocol.SideChatCreateResponse{Session: protocol.SessionSnapshot{ID: "side", WorkspaceID: "ws-1", SideChatOf: "se-1"}})
	q.drainUntil(t, "the side chat", func() bool { return s.SideChatID.GetUntracked() == "side" })
	text := func(id string) string { return core.Untracked(s.Scope, func() string { return s.SideChatText(id) }) }
	if got := text("side"); got != "> The cache is cold.\n> Warm it first.\n\n" {
		t.Errorf("the field starts with %q", got)
	}
	if got := text("next"); got != "" {
		t.Errorf("the next side chat starts with %q", got)
	}
}

// A file attached to a side chat goes with its next message, also without words, and comes back when the message does not arrive.
func TestASideChatMessageCarriesItsFiles(t *testing.T) {
	s, d, q := newResendTest(t)
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer{sideChatDraftKey(s.ActiveHostID.GetUntracked(), "se-2"): {Notes: " "}}, nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, questionDraftMap{sideChatDraftKey(s.ActiveHostID.GetUntracked(), "se-2"): {"": {{Type: "image", Name: "a.png", Path: ".kaji/uploads/a.png", Data: "preview"}}}}, nil)
	files := func() int {
		return len(core.Untracked(s.Scope, func() []protocol.SessionAttachment { return s.SideChatFiles("se-2") }))
	}
	host := s.ActiveHostID.GetUntracked()
	s.ActiveHostID.Set("other")
	if files() != 0 {
		t.Fatal("a side chat on another host shows the original attachment")
	}
	s.ActiveHostID.Set(host)
	s.SendSideChatPrompt("se-2")
	var sent protocol.SendSessionMessageRequest
	sm := d.request(t, protocol.MsgSendSessionMsgReq, &sent)
	if sent.SessionID != "se-2" || len(sent.Attachments) != 1 || sent.Attachments[0].Path != ".kaji/uploads/a.png" || sent.Attachments[0].Data != "" {
		t.Fatalf("sends %+v", sent)
	}
	if files() != 0 {
		t.Error("the file waits for the next message as well")
	}
	d.answer(sm, protocol.SessionSnapshot{}, "the session is gone")
	q.drainUntil(t, "the file to come back", func() bool { return files() == 1 })
}
