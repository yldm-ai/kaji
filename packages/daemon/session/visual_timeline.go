//go:build !js

package session

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// visualItemID is the ID of the timeline item that shows a visual.
func visualItemID(visualID string) string { return "visual-" + visualID }

// ShownVisual returns the row of a visual that a session's chat shows, or an error that says it shows none with that ID.
func (m *Manager) ShownVisual(sessionID, visualID string) (protocol.TimelineRow, error) {
	row, ok, err := m.store.FindTimelineRowByItemID(sessionID, visualItemID(visualID))
	if err != nil {
		return protocol.TimelineRow{}, err
	}
	if !ok || row.Item.Type != protocol.TimelineVisual {
		return protocol.TimelineRow{}, fmt.Errorf("this chat shows no visual %q", visualID)
	}
	return row, nil
}

// AppendVisualTimeline appends a published visual's card to a session's timeline, in its active turn, and streams it to clients. The page itself is already stored at protocol.VisualPath(visualID) in the session's workspace. The cards of replaced leave the chat; their pages stay, as a fork of the session may still show them.
func (m *Manager) AppendVisualTimeline(sessionID, visualID, title string, height int, replaced ...protocol.TimelineRow) (protocol.TimelineRow, error) {
	if strings.TrimSpace(visualID) == "" {
		return protocol.TimelineRow{}, errors.New("visualId is required")
	}
	row, err := m.appendLiveTimelineItem(sessionID, protocol.TimelineItem{
		Type:         protocol.TimelineVisual,
		ID:           visualItemID(visualID),
		Title:        strings.TrimSpace(title),
		VisualID:     visualID,
		VisualHeight: protocol.ClampVisualHeight(height),
	})
	if err != nil {
		return protocol.TimelineRow{}, err
	}
	for _, old := range replaced {
		if err := m.store.RetireTimelineRow(sessionID, old.Sequence); err != nil {
			return row, err
		}
		m.invalidateTimelineView(sessionID)
		old.Retired = true
		if la, ok := m.lookup(sessionID); ok {
			m.broadcastRetired(la, []protocol.TimelineRow{old})
		}
	}
	return row, nil
}
