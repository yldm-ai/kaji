package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A reconnect reads the open transcript again, and a call that settled while it was read stays settled.
func TestReconnectReadsTheOpenSubagentTranscript(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.tsync = newTimelineSync()
	call := func(seq int64, status protocol.ToolCallStatus) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "se-1", Epoch: 1, Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c", ToolName: "Bash", ToolStatus: status}}
	}
	rows := s.SubagentTimelineSignal("se-1", "sub")
	rows.Set([]protocol.TimelineRow{call(1, protocol.ToolCallCompleted), call(2, protocol.ToolCallRunning)})
	s.SubagentViewer().Set(SubagentRef{ParentSessionID: "se-1", SubagentID: "sub"})

	s.restoreTimelineSync(s.Client())
	q.drain()
	var asked protocol.ProviderSubagentTimelineRequest
	req := d.next(t, &asked)
	if req.Type != protocol.MsgProviderSubagentTimelineReq || asked.ParentSessionID != "se-1" || asked.SubagentID != "sub" {
		t.Fatalf("asked %s %+v", req.Type, asked)
	}
	s.applySubagentStreamEvent(protocol.SessionStreamEvent{SessionID: "se-1", SubagentID: "sub", Row: new(call(2, protocol.ToolCallCompleted))})
	d.answerWith(req, protocol.ProviderSubagentTimelineResponse{Rows: []protocol.TimelineRow{call(1, protocol.ToolCallCompleted), call(2, protocol.ToolCallRunning), call(3, protocol.ToolCallCompleted)}, LastSequence: 3})
	q.drainUntil(t, "the rows of the gap", func() bool { return len(rows.GetUntracked()) == 3 })
	for i, r := range rows.GetUntracked() {
		if r.Sequence != int64(i+1) || r.Item.ToolStatus != protocol.ToolCallCompleted {
			t.Errorf("row %d is %d, %s", i, r.Sequence, r.Item.ToolStatus)
		}
	}
}
