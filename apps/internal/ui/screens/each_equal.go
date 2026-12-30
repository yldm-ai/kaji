package screens

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/state"
)

func EqualArenaGroupView(a, b ArenaGroupView) bool {
	return a.GroupID == b.GroupID &&
		a.Prompt == b.Prompt &&
		slices.EqualFunc(a.Lanes, b.Lanes, state.EqualWorkspace)
}
