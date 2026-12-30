package thread

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

func equalPhoneEntry(a, b chatview.PhoneEntry) bool {
	if a.Kind != b.Kind ||
		a.Key != b.Key ||
		a.Turn != b.Turn ||
		a.Live != b.Live ||
		a.Elapsed != b.Elapsed ||
		!state.EqualTime(a.At, b.At) ||
		!state.EqualShownRow(a.Row, b.Row) {
		return false
	}
	if len(a.Steps) != len(b.Steps) {
		return false
	}
	if len(a.Steps) == 0 || &a.Steps[0] == &b.Steps[0] {
		return true
	}
	return slices.EqualFunc(a.Steps, b.Steps, state.EqualShownRow)
}
