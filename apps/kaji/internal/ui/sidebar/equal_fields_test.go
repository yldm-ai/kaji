package sidebar

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalCheckoutStatusPtr)
	fieldcheck.EveryField(t, equalCICheck)
	fieldcheck.EveryField(t, equalForgeInfoPtr)
	fieldcheck.EveryField(t, EqualHostGroup)
	fieldcheck.EveryField(t, EqualHostWorkspace)
	fieldcheck.EveryField(t, equalPullRequestPtr)
	fieldcheck.EveryField(t, EqualSidebarSection)
	fieldcheck.EveryField(t, EqualWorkspace)
	fieldcheck.EveryField(t, equalWorktreeRemovalErrorPtr)
}
