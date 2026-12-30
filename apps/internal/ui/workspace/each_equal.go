package workspace

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

func equalChatEntry(a, b chatview.Entry) bool {
	if a.Kind != b.Kind ||
		a.Key != b.Key ||
		a.HostSeq != b.HostSeq ||
		a.Expanded != b.Expanded ||
		a.Nested != b.Nested ||
		a.Summary != b.Summary ||
		a.Live != b.Live ||
		a.FirstReply != b.FirstReply ||
		a.LastReply != b.LastReply ||
		!state.EqualShownRow(a.Row, b.Row) {
		return false
	}
	if len(a.Calls) != len(b.Calls) {
		return false
	}
	if len(a.Calls) == 0 || &a.Calls[0] == &b.Calls[0] {
		return true
	}
	return slices.EqualFunc(a.Calls, b.Calls, state.EqualShownRow)
}
