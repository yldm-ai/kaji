package state

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalStudioProfile)
	fieldcheck.OnlyFields(t, EqualWaitingTerminal, "Terminal.ID", "Terminal.Title", "Workspace.ID", "Workspace.Title")
	fieldcheck.EveryField(t, sameLayout)
}
