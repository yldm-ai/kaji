package reviewdata

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalAskedPtr)
	fieldcheck.EveryField(t, equalRestackPtr)
	fieldcheck.EveryField(t, EqualShownRow)
	fieldcheck.EveryField(t, EqualTimelineItem)
	fieldcheck.EveryField(t, EqualTimelineRow)
	fieldcheck.EveryField(t, equalToolCallDetailPtr)
	fieldcheck.EveryField(t, equalTurnStallPtr)
}
