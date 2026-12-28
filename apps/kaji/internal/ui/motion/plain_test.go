package motion

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

// A row that others can be dropped on keeps the line of a row on its own.
func TestPlainRowSeesThroughADropTarget(t *testing.T) {
	row := FormRow{Icon: lucide.ScrollText}
	_, want := plainRow(row)
	node, got := plainRow(dragdrop.Target{View: core.View{Children: []core.Node{row}}})
	if _, ok := node.(dragdrop.Target); !ok || got != want || got <= plainRowPad {
		t.Errorf("line of a dropped-on row starts at %v in a %T, on its own at %v", got, node, want)
	}
}
