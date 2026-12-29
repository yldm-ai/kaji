package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalTerminalTab)
	fieldcheck.EveryField(t, equalSchedule)
	fieldcheck.EveryField(t, equalScheduleHookPtr)
	fieldcheck.EveryField(t, equalScheduleDeferralPtr)
	fieldcheck.EveryField(t, equalScheduleWebhookPtr)
	fieldcheck.EveryField(t, equalSchedulePRTriggerPtr)
	fieldcheck.EveryField(t, equalScheduleTroublePtr)
	fieldcheck.EveryField(t, equalCommitGraphCommit)
	fieldcheck.EveryField(t, equalShipActionView)
}
