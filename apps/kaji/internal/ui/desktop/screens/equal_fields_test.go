package screens

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalCICheck)
	fieldcheck.EveryField(t, equalHomeRow)
	fieldcheck.EveryField(t, equalHomeSectionView)
	fieldcheck.EveryField(t, equalPullRequestInfo)
	fieldcheck.EveryField(t, samePull)
}
