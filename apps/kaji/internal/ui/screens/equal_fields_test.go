package screens

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, EqualArenaGroupView)
	fieldcheck.EveryField(t, equalBackgroundWorkItem)
	fieldcheck.EveryField(t, EqualBoardCard)
	fieldcheck.EveryField(t, EqualBot)
	fieldcheck.EveryField(t, EqualBotAccessRule)
	fieldcheck.EveryField(t, EqualBotConnector)
	fieldcheck.EveryField(t, EqualBotGroup)
	fieldcheck.EveryField(t, EqualBotGroupMessage)
	fieldcheck.EveryField(t, EqualBotItem)
	fieldcheck.EveryField(t, EqualBotItemComment)
	fieldcheck.EveryField(t, EqualBotSuggestion)
	fieldcheck.EveryField(t, EqualControlRequest)
	// Which workspaces a row stands for is not shown, and only the list itself, which keeps them, asks for them.
	fieldcheck.EveryField(t, EqualControlRow, "workspaces")
	fieldcheck.EveryField(t, equalLaterMessage)
	fieldcheck.EveryField(t, equalMoveProposalPtr)
	fieldcheck.EveryField(t, EqualPermissionRequest)
	fieldcheck.EveryField(t, equalPersistencePtr)
	fieldcheck.EveryField(t, equalProviderSubagent)
	fieldcheck.EveryField(t, equalQuestionItem)
	fieldcheck.EveryField(t, equalQuestionRequest)
	fieldcheck.EveryField(t, equalQueuedMessage)
	fieldcheck.EveryField(t, equalRestackPtr)
	fieldcheck.EveryField(t, equalResultDay)
	fieldcheck.EveryField(t, equalScheduleHookResultPtr)
	fieldcheck.EveryField(t, equalScheduleRun)
	fieldcheck.EveryField(t, equalScheduleRunTriggerPtr)
	fieldcheck.EveryField(t, equalSessionGoalPtr)
	fieldcheck.EveryField(t, equalSessionLimitsPtr)
	fieldcheck.EveryField(t, EqualSessionSnapshot)
	fieldcheck.EveryField(t, EqualSlotCard)
	fieldcheck.EveryField(t, equalStudioEmployee)
	fieldcheck.EveryField(t, EqualTimelineItem)
	fieldcheck.EveryField(t, EqualTimelineRow)
	fieldcheck.EveryField(t, equalToolCallDetailPtr)
	fieldcheck.EveryField(t, equalTurnStallPtr)
	fieldcheck.EveryField(t, equalUsageLimitPtr)
	fieldcheck.EveryField(t, equalUsageSnapshot)
	fieldcheck.EveryField(t, equalWaitingOnPtr)
	fieldcheck.EveryField(t, EqualWorkspace)
	fieldcheck.EveryField(t, equalWorktreeRemovalErrorPtr)
}
