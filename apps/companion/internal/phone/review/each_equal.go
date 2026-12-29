package review

import (
	"slices"
	"unsafe"

	"github.com/yldm-ai/kaji/apps/internal/chatview"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
)

func EqualStep(a, b chatview.Step) bool {
	if a.Key != b.Key || len(a.Rows) != len(b.Rows) {
		return false
	}
	if len(a.Rows) == 0 || unsafe.SliceData(a.Rows) == unsafe.SliceData(b.Rows) {
		return true
	}
	return slices.EqualFunc(a.Rows, b.Rows, reviewdata.EqualTimelineRow)
}
