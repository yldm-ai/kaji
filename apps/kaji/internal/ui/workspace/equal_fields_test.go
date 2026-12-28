package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualBackgroundWorkItem)
	fieldcheck.EveryField(t, EqualBotItem)
	fieldcheck.EveryField(t, equalBotItemComment)
	fieldcheck.EveryField(t, equalChatEntry)
	fieldcheck.EveryField(t, EqualFileEntry)
	fieldcheck.OnlyFields(t, equalFolderRepository, "Path", "Status.Branch", "Status.ChangedFiles", "Status.Ahead", "Status.Behind")
	fieldcheck.EveryField(t, EqualLaterMessage)
	fieldcheck.EveryField(t, equalMoveProposalPtr)
	fieldcheck.EveryField(t, EqualOpenFileTab)
	fieldcheck.EveryField(t, EqualOutboxEntry)
	fieldcheck.EveryField(t, EqualPermissionRequest)
	fieldcheck.EveryField(t, equalPersistencePtr)
	fieldcheck.EveryField(t, EqualProviderSubagent)
	fieldcheck.EveryField(t, equalPRThread)
	fieldcheck.EveryField(t, equalPRTimelineItem)
	fieldcheck.EveryField(t, equalQuestionItem)
	fieldcheck.EveryField(t, EqualQuestionRequest)
	fieldcheck.EveryField(t, EqualQueuedMessage)
	fieldcheck.EveryField(t, EqualReviewComment)
	fieldcheck.EveryField(t, equalReviewNote)
	fieldcheck.EveryField(t, EqualScriptStatus)
	fieldcheck.EveryField(t, equalSessionGoalPtr)
	fieldcheck.EveryField(t, equalSessionLimitsPtr)
	fieldcheck.EveryField(t, EqualSessionSnapshot)
	fieldcheck.EveryField(t, EqualSwarm)
	fieldcheck.EveryField(t, equalSwarmBudget)
	fieldcheck.EveryField(t, EqualSwarmTask)
	fieldcheck.EveryField(t, EqualTerminalInfo)
	fieldcheck.EveryField(t, EqualTurnDiff)
	fieldcheck.EveryField(t, equalUsageLimitPtr)
	fieldcheck.EveryField(t, equalWaitingOnPtr)
	fieldcheck.EveryField(t, equalSwarmMessage)
}
