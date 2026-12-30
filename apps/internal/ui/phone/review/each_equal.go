package review

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
)

func EqualStep(a, b chatview.Step) bool {
	if a.Key != b.Key || len(a.Rows) != len(b.Rows) {
		return false
	}
	if len(a.Rows) == 0 || &a.Rows[0] == &b.Rows[0] {
		return true
	}
	return slices.EqualFunc(a.Rows, b.Rows, reviewdata.EqualTimelineRow)
}
