package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalChatEntry)
	fieldcheck.OnlyFields(t, equalFolderRepository, "Path", "Status.Branch", "Status.ChangedFiles", "Status.Ahead", "Status.Behind")
	fieldcheck.EveryField(t, EqualSwarm)
	fieldcheck.EveryField(t, equalSwarmBudget)
	fieldcheck.EveryField(t, EqualSwarmTask)
	fieldcheck.EveryField(t, equalSwarmMessage)
}
