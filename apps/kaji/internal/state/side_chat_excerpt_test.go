package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A side chat about a selection opens with it quoted in its field, once, and sends nothing by itself.
func TestASideChatOpensWithTheSelectionQuoted(t *testing.T) {
	s, d, q := newResendTest(t)
	s.SideChatID, s.SplitPane, s.ActivePane = core.NewSignal(s.Scope, ""), core.NewSignal(s.Scope, PaneKind("")), core.NewSignal(s.Scope, PaneChat)
	s.AskAboutInSideChat(" The cache is cold.\nWarm it first. ")
	var create protocol.SideChatCreateRequest
	sm := d.request(t, protocol.MsgSessionSideChatCreateReq, &create)
	if create.ParentSessionID != "se-1" || create.Prompt != "" {
		t.Fatalf("asks for %+v", create)
	}
	d.answerWith(sm, protocol.SideChatCreateResponse{Session: protocol.SessionSnapshot{ID: "side", WorkspaceID: "ws-1", SideChatOf: "se-1"}})
	q.drainUntil(t, "the side chat", func() bool { return s.SideChatID.GetUntracked() == "side" })
	if got := s.TakeSideChatOpening(); got != "> The cache is cold.\n> Warm it first.\n\n" {
		t.Errorf("the field starts with %q", got)
	}
	if got := s.TakeSideChatOpening(); got != "" {
		t.Errorf("the next side chat starts with %q", got)
	}
}
