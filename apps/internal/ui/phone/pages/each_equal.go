package pages

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/state"
)

func equalBotLine(a, b botLine) bool {
	return state.EqualTimelineRow(a.Row, b.Row) && slices.EqualFunc(a.Work, b.Work, state.EqualTimelineRow)
}

func equalTeamRoom(a, b teamRoom) bool {
	return a.Key == b.Key && a.Name == b.Name && slices.Equal(a.People, b.People)
}
