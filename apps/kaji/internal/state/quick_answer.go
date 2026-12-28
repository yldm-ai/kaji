package state

import "github.com/yldm-ai/kaji/packages/protocol"

// QuickAnswer is a task the quick task panel started and shows the answer to. SessionID is "" until its session exists.
type QuickAnswer struct{ Key, HostID, Text, SessionID string }

// QuickAnswer is the task whose answer the quick task panel shows, zero for none: also once its session is gone or the app shows another host (tracked).
func (h *HomeState) QuickAnswer() QuickAnswer {
	q := h.quick.Get()
	if q.HostID != h.app.ActiveHostID.Get() || q.SessionID != "" && h.app.Session(q.SessionID) == nil {
		return QuickAnswer{}
	}
	return q
}

// CloseQuickAnswer gives the quick task panel back to the next task. The session goes on.
func (h *HomeState) CloseQuickAnswer() { h.quick.Set(QuickAnswer{}) }

// quickOnScreen is the session whose answer the quick task panel shows now, "" for none (tracked).
func (h *HomeState) quickOnScreen() string {
	if !h.QuickShown.Get() {
		return ""
	}
	return h.QuickAnswer().SessionID
}

// QuickAnswerRows are the rows of a conversation the quick task panel shows: what was asked and answered, and what went wrong. The steps between them are in Kaji.
func QuickAnswerRows(rows []protocol.TimelineRow) []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineError, protocol.TimelineTurnInterrupted:
			out = append(out, r)
		}
	}
	return out
}

// QuickAnswerStep is the tool call the agent works on at the end of rows, nil when it does something else.
func QuickAnswerStep(rows []protocol.TimelineRow) *protocol.TimelineItem {
	if len(rows) == 0 || rows[len(rows)-1].Item.Type != protocol.TimelineToolCall {
		return nil
	}
	return &rows[len(rows)-1].Item
}
