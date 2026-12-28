package usageview

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalPinnedGroup)
	fieldcheck.EveryField(t, equalPinnedWindow)
	fieldcheck.EveryField(t, equalResourceGroup)
	fieldcheck.EveryField(t, equalUsageSnapshot)
	fieldcheck.EveryField(t, equalHistoryBar)
	fieldcheck.EveryField(t, equalHistoryMonth)
}
