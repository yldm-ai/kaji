package state

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fieldcheck"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A row that compares equal although a field changed keeps showing the old value, so every comparison has to look at every field.
func TestEqualityLooksAtEveryField(t *testing.T) {
	fieldcheck.EveryField(t, equalStudioProfile)
	fieldcheck.OnlyFields(t, EqualWaitingTerminal, "Terminal.ID", "Terminal.Title", "Workspace.ID", "Workspace.Title")
	fieldcheck.EveryField(t, sameLayout)
	fieldcheck.EveryField(t, EqualCheckoutStatusPtr)
	fieldcheck.EveryField(t, EqualWorkspace)
	fieldcheck.EveryField(t, EqualPermissionRequest)
	fieldcheck.EveryField(t, equalSessionNeed)
	fieldcheck.EveryField(t, equalSessionTestResultsPtr)
	fieldcheck.EveryField(t, equalSessionTodoProgressPtr)
	fieldcheck.EveryField(t, equalSessionRecheckPtr)
	fieldcheck.EveryField(t, equalSessionProgressPtr)
	fieldcheck.EveryField(t, equalSessionFinishPtr)
	fieldcheck.EveryField(t, EqualSessionSnapshot)
	fieldcheck.EveryField(t, EqualSlotCard)
	fieldcheck.EveryField(t, EqualHomeRow)
	fieldcheck.EveryField(t, EqualHomeSectionView)
	fieldcheck.EveryField(t, EqualTaskEntry)
	fieldcheck.EveryField(t, EqualTaskFamily)
	fieldcheck.EveryField(t, EqualCICheck)
	fieldcheck.EveryField(t, EqualPullRequestPtr)
	fieldcheck.EveryField(t, equalForgeInfoPtr)
	fieldcheck.EveryField(t, equalWorktreeRemovalErrorPtr)
	fieldcheck.EveryField(t, EqualQueuedMessage)
	fieldcheck.EveryField(t, EqualLaterMessage)
	fieldcheck.EveryField(t, equalQuestionItem)
	fieldcheck.EveryField(t, EqualQuestionRequest)
	fieldcheck.EveryField(t, equalPersistencePtr)
	fieldcheck.EveryField(t, EqualBackgroundWorkItem)
	fieldcheck.EveryField(t, EqualProviderSubagent)
	fieldcheck.EveryField(t, equalWaitingOnPtr)
	fieldcheck.EveryField(t, equalUsageLimitPtr)
	fieldcheck.EveryField(t, equalSessionGoalPtr)
	fieldcheck.EveryField(t, equalSessionLimitsPtr)
	fieldcheck.EveryField(t, equalMoveProposalPtr)
	fieldcheck.EveryField(t, EqualBot)
	fieldcheck.EveryField(t, EqualBotGroup)
	fieldcheck.EveryField(t, equalScheduleHookPtr)
	fieldcheck.EveryField(t, equalScheduleDeferralPtr)
	fieldcheck.EveryField(t, equalScheduleWebhookPtr)
	fieldcheck.EveryField(t, equalSchedulePRTriggerPtr)
	fieldcheck.EveryField(t, equalScheduleTroublePtr)
	fieldcheck.EveryField(t, EqualSchedule)
	fieldcheck.EveryField(t, EqualTerminalTab)
	fieldcheck.EveryField(t, EqualStudioEmployeePtr)
	fieldcheck.EveryField(t, EqualHomeDispatch)
	fieldcheck.EveryField(t, EqualProject)
	fieldcheck.EveryField(t, EqualHomeProject)
	fieldcheck.EveryField(t, EqualHomeProjectGroup)
	fieldcheck.EveryField(t, EqualUsageSnapshot)
	fieldcheck.EveryField(t, EqualBoardCard)
	fieldcheck.EveryField(t, EqualBotItemComment)
	fieldcheck.EveryField(t, EqualBotItem)
	fieldcheck.EveryField(t, EqualBotGroupMessage)
	fieldcheck.EveryField(t, EqualBotSuggestion)
	fieldcheck.EveryField(t, EqualBotConnector)
	fieldcheck.EveryField(t, EqualBotAccessRule)
	fieldcheck.EveryField(t, EqualControlRequest)
	// Which workspaces a row stands for is not shown, and only the list itself, which keeps them, asks for them.
	fieldcheck.EveryField(t, EqualControlRow, "workspaces")
	fieldcheck.EveryField(t, equalToolCallDetailPtr)
	fieldcheck.EveryField(t, equalTurnStallPtr)
	fieldcheck.EveryField(t, equalRestackPtr)
	fieldcheck.EveryField(t, EqualTimelineItem)
	fieldcheck.EveryField(t, EqualTimelineRow)
	fieldcheck.EveryField(t, EqualSidebarSection)
	fieldcheck.EveryField(t, EqualHostWorkspace)
	fieldcheck.EveryField(t, EqualHostGroup)
	fieldcheck.EveryField(t, EqualOpenFileTab)
	fieldcheck.EveryField(t, EqualTerminalInfo)
	fieldcheck.EveryField(t, EqualOutboxEntry)
	fieldcheck.EveryField(t, EqualScriptStatus)
	fieldcheck.EveryField(t, EqualFileEntry)
	fieldcheck.EveryField(t, EqualTurnDiff)
	fieldcheck.EveryField(t, equalReviewNote)
	fieldcheck.EveryField(t, equalPRTimelineItem)
	fieldcheck.EveryField(t, equalPRThread)
	fieldcheck.EveryField(t, EqualReviewComment)
	fieldcheck.EveryField(t, equalAskedPtr)
	fieldcheck.EveryField(t, EqualShownRow)
	fieldcheck.EveryField(t, EqualScriptConfig)
	fieldcheck.EveryField(t, EqualProjectWorkspaceCleanupPtr)
	fieldcheck.EveryField(t, EqualStudioMissionPtr)
	fieldcheck.EveryField(t, EqualSessionConfigPtr)
}

func TestQuestionThatTurnsOptionsOnlyIsAnotherQuestion(t *testing.T) {
	q := protocol.SessionQuestionItem{Question: "Which one?", Options: []protocol.SessionQuestionOption{{Label: "A"}, {Label: "B"}}}
	only := q
	only.OptionsOnly = true
	if !equalQuestionItem(q, q) || equalQuestionItem(q, only) {
		t.Fatal("expected OptionsOnly change to be detected")
	}
}

func TestEqualTimelineItemSeesInterruptedAndHandover(t *testing.T) {
	base := protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped}
	diff := base
	diff.Interrupted = protocol.TurnInterruptedDaemonExit
	if EqualTimelineItem(base, diff) {
		t.Fatal("equalTimelineItem missed Interrupted change")
	}
	h1 := protocol.TimelineItem{Type: protocol.TimelineModelBackup, Handover: &protocol.ModelHandover{FromModel: "a", ToModel: "b"}}
	h2 := protocol.TimelineItem{Type: protocol.TimelineModelBackup, Handover: &protocol.ModelHandover{FromModel: "a", ToModel: "c"}}
	if EqualTimelineItem(h1, h2) {
		t.Fatal("equalTimelineItem missed Handover change")
	}
}
