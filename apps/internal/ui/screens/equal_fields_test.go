package screens

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualArenaGroupView)
	fieldcheck.EveryField(t, equalResultDay)
	fieldcheck.EveryField(t, equalScheduleHookResultPtr)
	fieldcheck.EveryField(t, equalScheduleRun)
	fieldcheck.EveryField(t, equalScheduleRunTriggerPtr)
	fieldcheck.EveryField(t, equalUsageCard)
}
