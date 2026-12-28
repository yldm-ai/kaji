package screens

import (
	"testing"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualWorkspace)
	fieldcheck.EveryField(t, EqualSessionSnapshot)
	fieldcheck.EveryField(t, EqualBoardCard)
	fieldcheck.EveryField(t, EqualBot)
	fieldcheck.EveryField(t, EqualBotGroup)
	fieldcheck.EveryField(t, EqualBotItem)
	fieldcheck.EveryField(t, EqualBotGroupMessage)
	fieldcheck.EveryField(t, EqualBotSuggestion)
	fieldcheck.EveryField(t, EqualBotConnector)
	fieldcheck.EveryField(t, EqualBotAccessRule)
	fieldcheck.EveryField(t, EqualTimelineRow)
	fieldcheck.EveryField(t, EqualSlotCard)
	fieldcheck.EveryField(t, EqualControlRow)
	fieldcheck.EveryField(t, equalUsageSnapshot)
	fieldcheck.EveryField(t, companydata.EqualProject)
	fieldcheck.EveryField(t, companydata.EqualHomeProject)
	fieldcheck.EveryField(t, companydata.EqualHomeDispatch)
}
