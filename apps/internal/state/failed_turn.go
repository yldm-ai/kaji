package state

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// FailedTurnRepair is the page that gets somebody past a failed turn's error, whose text is reason, "" when none does. A daemon that named the kind of the failure decides over the words.
func FailedTurnRepair(item protocol.TimelineItem, reason string) string {
	if MayWorkAgain(item) {
		return ""
	}
	return RepairSetting(reason, "")
}

// MayWorkAgain reports whether the turn that failed with item only waits for something outside Kaji, so that its message can be sent again as it is.
func MayWorkAgain(item protocol.TimelineItem) bool {
	return item.ErrorCode == protocol.ErrorCodeTurnServiceAway || item.ErrorCode == protocol.ErrorCodeTurnFolderHeld
}

// OpenProviderDetails shows the details of the agent id in Settings, where it signs in.
func (s *AppState) OpenProviderDetails(id string) {
	s.forgetSignIn(id)
	s.ProviderDetails.Set(id)
	s.OpenSetting(SettingsProviders)
}

// TurnEndedAt reports whether row seq is the last one of a session that is not at work (tracked).
func (s *AppState) TurnEndedAt(sessionID string, seq int64) bool {
	rows := s.TimelineSignal(sessionID).Get()
	if len(rows) == 0 || rows[len(rows)-1].Sequence != seq {
		return false
	}
	a := s.Session(sessionID)
	return a == nil || a.Status != protocol.SessionStatusRunning && a.Status != protocol.SessionStatusInitializing
}

// RetryFailedTurn sends the message whose turn failed at row seq again, with its attachments and in its own place, so that the conversation has it once.
func (s *AppState) RetryFailedTurn(sessionID string, seq int64) {
	rows := s.TimelineSignal(sessionID).GetUntracked()
	for _, row := range slices.Backward(rows) {
		if row.Sequence < seq && row.Item.Type == protocol.TimelineUserMessage {
			s.ResendMessage(MessageResend{SessionID: sessionID, Seq: row.Sequence, Text: SentText(row), Attachments: row.Item.Attachments})
			return
		}
	}
}
