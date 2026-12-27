package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestQuickAnswerBelongsToItsHostAndSession(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	h.quick.Set(QuickAnswer{Key: "k", HostID: "local", Text: "how many boats?"})
	if h.QuickAnswer().Key != "k" {
		t.Fatal("a task that is still being started has no place in the panel")
	}
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s1"}})
	h.quick.Set(QuickAnswer{Key: "k", HostID: "local", SessionID: "s1"})
	if got := h.quickOnScreen(); got != "" {
		t.Errorf("%q counts as on screen while the panel is hidden", got)
	}
	h.QuickShown.Set(true)
	if got := h.quickOnScreen(); got != "s1" {
		t.Errorf("on screen is %q, want s1", got)
	}
	s.ActiveHostID.Set("remote")
	if h.QuickAnswer() != (QuickAnswer{}) {
		t.Error("the answer of another computer shows")
	}
	s.ActiveHostID.Set("local")
	s.Sessions.Set(nil)
	if h.QuickAnswer() != (QuickAnswer{}) {
		t.Error("the answer of a deleted session shows")
	}
}

func TestQuickAnswerRows(t *testing.T) {
	row := func(typ protocol.TimelineItemType) protocol.TimelineRow {
		return protocol.TimelineRow{Item: protocol.TimelineItem{Type: typ, ToolName: "Read"}}
	}
	rows := []protocol.TimelineRow{row(protocol.TimelineUserMessage), row(protocol.TimelineReasoning), row(protocol.TimelineToolCall), row(protocol.TimelineAssistantMessage), row(protocol.TimelineNotification), row(protocol.TimelineError)}
	got := QuickAnswerRows(rows)
	if len(got) != 3 || got[0].Item.Type != protocol.TimelineUserMessage || got[1].Item.Type != protocol.TimelineAssistantMessage || got[2].Item.Type != protocol.TimelineError {
		t.Errorf("the panel shows %+v", got)
	}
	if QuickAnswerStep(rows) != nil {
		t.Error("a finished answer has a step")
	}
	if step := QuickAnswerStep(rows[:3]); step == nil || step.ToolName != "Read" {
		t.Errorf("the step at work is %v", step)
	}
}
