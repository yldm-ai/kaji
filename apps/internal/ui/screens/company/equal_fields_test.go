package company

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualCheckoutStatusPtr)
	fieldcheck.EveryField(t, equalCICheck)
	fieldcheck.EveryField(t, equalControlEmployee)
	fieldcheck.EveryField(t, EqualStudioEmployeePtr)
	fieldcheck.EveryField(t, equalForgeInfoPtr)
	fieldcheck.EveryField(t, EqualHomeDispatch)
	fieldcheck.EveryField(t, EqualHomeProject)
	fieldcheck.EveryField(t, EqualHomeProjectGroup)
	fieldcheck.EveryField(t, EqualProject)
	fieldcheck.EveryField(t, equalPullRequestPtr)
}
