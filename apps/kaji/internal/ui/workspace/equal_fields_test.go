package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualSessionSnapshot)
	fieldcheck.EveryField(t, EqualQueuedMessage)
	fieldcheck.EveryField(t, EqualLaterMessage)
	fieldcheck.EveryField(t, EqualPermissionRequest)
	fieldcheck.EveryField(t, EqualQuestionRequest)
	fieldcheck.EveryField(t, EqualBackgroundWorkItem)
	fieldcheck.EveryField(t, EqualProviderSubagent)
	fieldcheck.EveryField(t, EqualOpenFileTab)
	fieldcheck.EveryField(t, EqualTerminalInfo)
	fieldcheck.EveryField(t, EqualOutboxEntry)
	fieldcheck.EveryField(t, EqualScriptStatus)
	fieldcheck.EveryField(t, EqualTurnDiff)
	fieldcheck.EveryField(t, EqualReviewComment)
	fieldcheck.EveryField(t, EqualBotItem)
}
