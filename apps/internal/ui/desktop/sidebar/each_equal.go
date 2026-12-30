package sidebar

import (
	"maps"
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/state"
)

func equalShortcutSession(a, b shortcutSession) bool {
	return a.id == b.id &&
		a.title == b.title &&
		a.workspace == b.workspace &&
		a.workspaceID == b.workspaceID &&
		a.bucket == b.bucket &&
		a.place == b.place &&
		a.qualify == b.qualify &&
		state.EqualTime(a.updated, b.updated)
}

func equalShortcutSessions(a, b []shortcutSession) bool {
	return slices.EqualFunc(a, b, equalShortcutSession)
}

func equalShortcutGroups(a, b [shortcutGroupCount][]shortcutSession) bool {
	for i := range a {
		if !slices.EqualFunc(a[i], b[i], equalShortcutSession) {
			return false
		}
	}
	return true
}

func equalShortcutThreads(a, b map[string][]shortcutSession) bool {
	return maps.EqualFunc(a, b, equalShortcutSessions)
}
