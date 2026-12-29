package state

import (
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func EqualTime(a, b time.Time) bool {
	return a == b || a.Equal(b)
}

func EqualTimePtr(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return EqualTime(*a, *b)
}

func EqualPtr[T comparable](a, b *T) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalDeepPtr[T any](a, b *T) bool {
	return a == b || a != nil && b != nil && reflect.DeepEqual(a, b)
}

func equalAnyMap(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func equalCICheck(a, b protocol.CICheck) bool {
	return a.Name == b.Name &&
		a.Status == b.Status &&
		a.Conclusion == b.Conclusion &&
		a.URL == b.URL &&
		slices.Equal(a.Traits, b.Traits)
}

func equalPullRequestPtr(a, b *protocol.PullRequestInfo) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Number == b.Number &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		a.State == b.State &&
		a.URL == b.URL &&
		a.Author == b.Author &&
		a.HeadBranch == b.HeadBranch &&
		a.BaseBranch == b.BaseBranch &&
		a.Draft == b.Draft &&
		EqualPtr(a.Mergeable, b.Mergeable) &&
		a.MergeStateStatus == b.MergeStateStatus &&
		a.AutoMerge == b.AutoMerge &&
		slices.EqualFunc(a.Checks, b.Checks, equalCICheck) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		EqualTimePtr(a.MergedAt, b.MergedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.Forge == b.Forge &&
		a.ProjectPath == b.ProjectPath &&
		a.ReviewDecision == b.ReviewDecision &&
		a.Additions == b.Additions &&
		a.Deletions == b.Deletions &&
		a.ChangedFiles == b.ChangedFiles
}

func equalForgeInfoPtr(a, b *protocol.ForgeInfo) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ID == b.ID &&
		a.Host == b.Host &&
		a.RepoPath == b.RepoPath &&
		a.WebURL == b.WebURL &&
		a.CLIInstalled == b.CLIInstalled &&
		EqualPtr(a.SignedIn, b.SignedIn)
}

func EqualCheckoutStatusPtr(a, b *protocol.CheckoutStatus) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Cwd == b.Cwd &&
		a.IsGitRepo == b.IsGitRepo &&
		a.GitMissing == b.GitMissing &&
		a.Dir == b.Dir &&
		a.Branch == b.Branch &&
		a.BaseBranch == b.BaseBranch &&
		a.Upstream == b.Upstream &&
		a.Ahead == b.Ahead &&
		a.Behind == b.Behind &&
		a.Dirty == b.Dirty &&
		a.StagedCount == b.StagedCount &&
		a.ChangedFiles == b.ChangedFiles &&
		a.ModifiedCount == b.ModifiedCount &&
		a.Untracked == b.Untracked &&
		a.Additions == b.Additions &&
		a.Deletions == b.Deletions &&
		equalPullRequestPtr(a.PullRequest, b.PullRequest) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.HasOrigin == b.HasOrigin &&
		a.Unmerged == b.Unmerged &&
		equalForgeInfoPtr(a.Forge, b.Forge) &&
		slices.Equal(a.ConflictFiles, b.ConflictFiles) &&
		a.Operation == b.Operation
}

func equalWorktreeRemovalErrorPtr(a, b *protocol.WorktreeRemovalError) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Message == b.Message &&
		a.Partial == b.Partial &&
		a.Force == b.Force &&
		EqualTime(a.At, b.At)
}

func EqualWorkspace(a, b protocol.Workspace) bool {
	return a.ID == b.ID &&
		a.ProjectID == b.ProjectID &&
		a.Title == b.Title &&
		a.TitleSource == b.TitleSource &&
		a.Cwd == b.Cwd &&
		a.Kind == b.Kind &&
		a.Branch == b.Branch &&
		a.BaseBranch == b.BaseBranch &&
		a.Pinned == b.Pinned &&
		a.Archived == b.Archived &&
		slices.Equal(a.LabelIDs, b.LabelIDs) &&
		a.BoardStatus == b.BoardStatus &&
		maps.Equal(a.Env, b.Env) &&
		a.ArenaGroupID == b.ArenaGroupID &&
		a.ArenaPrompt == b.ArenaPrompt &&
		EqualCheckoutStatusPtr(a.CheckoutStatus, b.CheckoutStatus) &&
		slices.Equal(a.ActiveSessionIDs, b.ActiveSessionIDs) &&
		a.Sequence == b.Sequence &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		EqualTimePtr(a.ArchivedAt, b.ArchivedAt) &&
		a.OriginalWorkDir == b.OriginalWorkDir &&
		a.ArenaStart == b.ArenaStart &&
		a.ArenaCheck.Equal(b.ArenaCheck) &&
		slices.Equal(a.ArchivedSessionIDs, b.ArchivedSessionIDs) &&
		slices.Equal(a.RepositoryWorktrees, b.RepositoryWorktrees) &&
		slices.Equal(a.ExtraDirs, b.ExtraDirs) &&
		equalWorktreeRemovalErrorPtr(a.WorktreeRemovalError, b.WorktreeRemovalError) &&
		a.WorktreePort == b.WorktreePort &&
		a.SetupBlocked == b.SetupBlocked &&
		a.AutoArchivedPRURL == b.AutoArchivedPRURL &&
		EqualPtr(a.UntrustedSource, b.UntrustedSource) &&
		EqualTimePtr(a.SnoozedUntil, b.SnoozedUntil) &&
		a.DoneMark == b.DoneMark &&
		a.Comment == b.Comment &&
		EqualTimePtr(a.CommentUpdatedAt, b.CommentUpdatedAt) &&
		a.ParentWorkspaceID == b.ParentWorkspaceID &&
		a.CreatedBy == b.CreatedBy &&
		a.CreatorSessionID == b.CreatorSessionID &&
		a.BoardCardID == b.BoardCardID &&
		a.Muted == b.Muted &&
		EqualTimePtr(a.MutedUntil, b.MutedUntil) &&
		a.Color == b.Color &&
		a.Topic == b.Topic &&
		a.TopicSource == b.TopicSource
}

func equalQueuedMessage(a, b protocol.QueuedMessage) bool {
	return a.ID == b.ID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.ClientMessageID == b.ClientMessageID &&
		EqualPtr(a.Source, b.Source) &&
		EqualPtr(a.TurnStallMinutes, b.TurnStallMinutes) &&
		a.Spoken == b.Spoken &&
		a.SentFor == b.SentFor &&
		a.Automation == b.Automation
}

func equalLaterMessage(a, b protocol.LaterMessage) bool {
	return a.ID == b.ID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		EqualTime(a.SendAt, b.SendAt) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.Error == b.Error
}

func EqualPermissionRequest(a, b protocol.SessionPermissionRequest) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.ToolName == b.ToolName &&
		a.Whole == b.Whole &&
		a.Title == b.Title &&
		a.Description == b.Description &&
		a.Command == b.Command &&
		a.FilePath == b.FilePath &&
		equalAnyMap(a.Input, b.Input) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.Resolved == b.Resolved &&
		a.Decision == b.Decision &&
		a.ToolKind == b.ToolKind &&
		slices.Equal(a.AlwaysRules, b.AlwaysRules) &&
		EqualPtr(a.App, b.App) &&
		EqualPtr(a.AutoReview, b.AutoReview)
}

func equalQuestionItem(a, b protocol.SessionQuestionItem) bool {
	return a.Header == b.Header &&
		a.Question == b.Question &&
		a.MultiSelect == b.MultiSelect &&
		a.OptionsOnly == b.OptionsOnly &&
		a.Secret == b.Secret &&
		slices.Equal(a.Options, b.Options)
}

func equalQuestionRequest(a, b protocol.SessionQuestionRequest) bool {
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.Kind == b.Kind &&
		a.Title == b.Title &&
		a.PlanText == b.PlanText &&
		a.Open == b.Open &&
		slices.EqualFunc(a.Questions, b.Questions, equalQuestionItem) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.Resolved == b.Resolved
}

func equalPersistencePtr(a, b *protocol.SessionPersistenceHandle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Provider == b.Provider &&
		a.ProviderSessionID == b.ProviderSessionID &&
		a.NativeHandle == b.NativeHandle &&
		equalAnyMap(a.Metadata, b.Metadata)
}

func equalBackgroundWorkItem(a, b protocol.BackgroundWorkItem) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Description == b.Description &&
		a.Command == b.Command &&
		EqualTime(a.StartedAt, b.StartedAt) &&
		a.CanStop == b.CanStop &&
		a.StopToken == b.StopToken &&
		a.HasOutput == b.HasOutput &&
		a.Idle == b.Idle
}

func equalProviderSubagent(a, b protocol.ProviderSubagent) bool {
	return a.ID == b.ID &&
		a.ParentSessionID == b.ParentSessionID &&
		a.ParentSubagentID == b.ParentSubagentID &&
		a.Provider == b.Provider &&
		a.Title == b.Title &&
		a.Description == b.Description &&
		a.Status == b.Status &&
		a.ToolCallID == b.ToolCallID &&
		a.Cwd == b.Cwd &&
		a.Subtitle == b.Subtitle &&
		a.Dismissed == b.Dismissed &&
		a.Background == b.Background &&
		a.Activity == b.Activity &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalWaitingOnPtr(a, b *protocol.SessionWaitingOn) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return slices.Equal(a.SessionIDs, b.SessionIDs) && a.Subagents == b.Subagents && a.Lock == b.Lock
}

func equalUsageLimitPtr(a, b *protocol.SessionUsageLimit) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.RunID == b.RunID &&
		EqualTimePtr(a.ResetAt, b.ResetAt) &&
		a.AutoResume == b.AutoResume &&
		a.Mode == b.Mode
}

func equalSessionGoalPtr(a, b *protocol.SessionGoal) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Objective == b.Objective &&
		a.Status == b.Status &&
		EqualTime(a.StartedAt, b.StartedAt) &&
		a.Turns == b.Turns &&
		a.TokensUsed == b.TokensUsed &&
		a.NoProgressStreak == b.NoProgressStreak &&
		a.MaxTurns == b.MaxTurns &&
		a.BudgetTokens == b.BudgetTokens &&
		a.NoProgressLimit == b.NoProgressLimit &&
		a.LastReason == b.LastReason &&
		EqualTimePtr(a.ResetAt, b.ResetAt) &&
		a.RunID == b.RunID &&
		a.Check == b.Check &&
		a.CheckFailures == b.CheckFailures &&
		a.CheckOutput == b.CheckOutput
}

func equalSessionLimitsPtr(a, b *protocol.SessionLimits) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return EqualPtr(a.TurnMaxMinutes, b.TurnMaxMinutes) &&
		EqualPtr(a.TurnMaxCostUSD, b.TurnMaxCostUSD) &&
		EqualPtr(a.MaxCostUSD, b.MaxCostUSD) &&
		EqualPtr(a.Budget, b.Budget) &&
		a.CostUsedUSD == b.CostUsedUSD &&
		a.CostUnknown == b.CostUnknown &&
		EqualPtr(a.Stop, b.Stop)
}

func equalMoveProposalPtr(a, b *protocol.SessionMoveProposal) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.Mode == b.Mode &&
		a.Reason == b.Reason &&
		EqualTime(a.RequestedAt, b.RequestedAt)
}

func equalSessionNeed(a, b protocol.SessionNeed) bool {
	return a.Kind == b.Kind &&
		a.Text == b.Text &&
		EqualTime(a.Since, b.Since) &&
		a.Routine == b.Routine
}

func equalSessionTestResultsPtr(a, b *protocol.SessionTestResults) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Passed == b.Passed &&
		a.Failed == b.Failed &&
		a.Skipped == b.Skipped &&
		a.Summary == b.Summary &&
		EqualTime(a.At, b.At)
}

func equalSessionTodoProgressPtr(a, b *protocol.SessionTodoProgress) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Done == b.Done &&
		a.Total == b.Total &&
		a.Current == b.Current &&
		EqualTime(a.At, b.At)
}

func equalSessionRecheckPtr(a, b *protocol.SessionRecheck) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Times == b.Times &&
		EqualTime(a.At, b.At) &&
		a.Restarted == b.Restarted
}

func equalSessionProgressPtr(a, b *protocol.SessionProgress) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Phase == b.Phase &&
		a.Activity == b.Activity &&
		EqualPtr(a.Percent, b.Percent) &&
		a.Step == b.Step &&
		a.Steps == b.Steps &&
		slices.EqualFunc(a.Needs, b.Needs, equalSessionNeed) &&
		a.PullRequest == b.PullRequest &&
		equalSessionTestResultsPtr(a.Tests, b.Tests) &&
		EqualTimePtr(a.ReportedAt, b.ReportedAt) &&
		equalSessionTodoProgressPtr(a.Todo, b.Todo) &&
		equalSessionRecheckPtr(a.Recheck, b.Recheck)
}

func equalSessionFinishPtr(a, b *protocol.SessionFinish) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return EqualTime(a.At, b.At) &&
		EqualPtr(a.Kept, b.Kept) &&
		a.AutoArchived == b.AutoArchived &&
		a.MergedPR == b.MergedPR &&
		a.Restored == b.Restored
}

func EqualWorkspacePtr(a, b *protocol.Workspace) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return EqualWorkspace(*a, *b)
}

func EqualSessionSnapshotPtr(a, b *protocol.SessionSnapshot) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return EqualSessionSnapshot(*a, *b)
}

func EqualSessionSnapshot(a, b protocol.SessionSnapshot) bool {
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.ProjectID == b.ProjectID &&
		a.Cwd == b.Cwd &&
		a.Title == b.Title &&
		a.TitleSource == b.TitleSource &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Mode == b.Mode &&
		a.ThinkingOption == b.ThinkingOption &&
		a.Status == b.Status &&
		a.ActiveTurnID == b.ActiveTurnID &&
		a.ParentSessionID == b.ParentSessionID &&
		a.Archived == b.Archived &&
		a.AttentionRequired == b.AttentionRequired &&
		a.AttentionReason == b.AttentionReason &&
		EqualTimePtr(a.AttentionTimestamp, b.AttentionTimestamp) &&
		a.LastError == b.LastError &&
		equalPersistencePtr(a.Persistence, b.Persistence) &&
		EqualPtr(a.Usage, b.Usage) &&
		slices.Equal(a.Metrics, b.Metrics) &&
		slices.EqualFunc(a.PendingPermissions, b.PendingPermissions, EqualPermissionRequest) &&
		slices.EqualFunc(a.PendingQuestions, b.PendingQuestions, equalQuestionRequest) &&
		slices.EqualFunc(a.QueuedMessages, b.QueuedMessages, equalQueuedMessage) &&
		slices.EqualFunc(a.LaterMessages, b.LaterMessages, equalLaterMessage) &&
		maps.Equal(a.Labels, b.Labels) &&
		equalAnyMap(a.ProviderOptions, b.ProviderOptions) &&
		a.Epoch == b.Epoch &&
		a.LastSequence == b.LastSequence &&
		a.Sequence == b.Sequence &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		EqualTimePtr(a.TurnStartedAt, b.TurnStartedAt) &&
		a.Activity == b.Activity &&
		slices.EqualFunc(a.BackgroundWork, b.BackgroundWork, equalBackgroundWorkItem) &&
		slices.EqualFunc(a.ProviderSubagents, b.ProviderSubagents, equalProviderSubagent) &&
		equalWaitingOnPtr(a.WaitingOn, b.WaitingOn) &&
		equalUsageLimitPtr(a.UsageLimit, b.UsageLimit) &&
		equalSessionGoalPtr(a.Goal, b.Goal) &&
		equalSessionLimitsPtr(a.Limits, b.Limits) &&
		a.LastUserText == b.LastUserText &&
		a.LastAssistantText == b.LastAssistantText &&
		EqualPtr(a.Recap, b.Recap) &&
		a.SideChatOf == b.SideChatOf &&
		a.ReadOnly == b.ReadOnly &&
		equalMoveProposalPtr(a.MoveProposal, b.MoveProposal) &&
		slices.Equal(a.RuleProposals, b.RuleProposals) &&
		EqualPtr(a.SkillProposal, b.SkillProposal) &&
		EqualPtr(a.AutoCompact, b.AutoCompact) &&
		slices.Equal(a.PermissionRules, b.PermissionRules) &&
		a.CompactionCount == b.CompactionCount &&
		a.Muted == b.Muted &&
		EqualTimePtr(a.MutedUntil, b.MutedUntil) &&
		a.ProfileID == b.ProfileID &&
		a.ProfileName == b.ProfileName &&
		slices.Equal(a.Rules, b.Rules) &&
		equalSessionProgressPtr(a.Progress, b.Progress) &&
		slices.Equal(a.FilesBeforeRewind, b.FilesBeforeRewind) &&
		a.WorkFolder == b.WorkFolder &&
		a.Work.Equal(b.Work) &&
		equalSessionFinishPtr(a.Finish, b.Finish) &&
		EqualPtr(a.TurnStallMinutes, b.TurnStallMinutes)
}

func EqualSlotCard(a, b SlotCard) bool {
	return a.Origin == b.Origin &&
		a.HostID == b.HostID &&
		a.ServerID == b.ServerID &&
		a.Key == b.Key &&
		a.Kind == b.Kind &&
		EqualSessionSnapshot(a.Session, b.Session) &&
		EqualPermissionRequest(a.Permission, b.Permission) &&
		equalQuestionRequest(a.Question, b.Question) &&
		EqualTime(a.Since, b.Since)
}

func EqualHomeRow(a, b HomeRow) bool {
	return a.Key == b.Key &&
		a.Section == b.Section &&
		a.HostID == b.HostID &&
		a.Offline == b.Offline &&
		EqualWorkspace(a.Workspace, b.Workspace) &&
		a.Kind == b.Kind &&
		EqualSessionSnapshot(a.Session, b.Session) &&
		EqualSlotCard(a.Card, b.Card) &&
		a.HasCard == b.HasCard &&
		slices.EqualFunc(a.Subs, b.Subs, EqualSlotCard) &&
		a.Sub == b.Sub &&
		EqualTime(a.Since, b.Since)
}

func EqualHomeSectionView(a, b HomeSectionView) bool {
	return a.Key == b.Key &&
		a.Count == b.Count &&
		a.More == b.More &&
		a.Collapsed == b.Collapsed &&
		EqualTimePtr(a.NextWake, b.NextWake) &&
		slices.EqualFunc(a.Rows, b.Rows, EqualHomeRow)
}

func EqualHomeSectionViews(a, b []HomeSectionView) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || &a[0] == &b[0] {
		return true
	}
	for i := range a {
		if !EqualHomeSectionView(a[i], b[i]) {
			return false
		}
	}
	return true
}

func EqualTaskEntry(a, b TaskEntry) bool {
	return a.SessionID == b.SessionID &&
		a.TranscriptID == b.TranscriptID &&
		a.Title == b.Title &&
		a.Kind == b.Kind &&
		EqualTime(a.Updated, b.Updated) &&
		a.Canceled == b.Canceled &&
		a.Waiting == b.Waiting
}

func EqualTaskFamily(a, b TaskFamily) bool {
	return EqualTaskEntry(a.Main, b.Main) &&
		slices.EqualFunc(a.Working, b.Working, EqualTaskEntry) &&
		slices.EqualFunc(a.Completed, b.Completed, EqualTaskEntry)
}
