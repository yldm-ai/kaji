package state

import (
	"bytes"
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

func EqualCICheck(a, b protocol.CICheck) bool {
	return a.Name == b.Name &&
		a.Status == b.Status &&
		a.Conclusion == b.Conclusion &&
		a.URL == b.URL &&
		slices.Equal(a.Traits, b.Traits)
}

func EqualPullRequestPtr(a, b *protocol.PullRequestInfo) bool {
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
		slices.EqualFunc(a.Checks, b.Checks, EqualCICheck) &&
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
		EqualPullRequestPtr(a.PullRequest, b.PullRequest) &&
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
		equalCardIssuePtr(a.Issue, b.Issue) &&
		a.Muted == b.Muted &&
		EqualTimePtr(a.MutedUntil, b.MutedUntil) &&
		a.Color == b.Color &&
		a.Topic == b.Topic &&
		a.TopicSource == b.TopicSource
}

func EqualQueuedMessage(a, b protocol.QueuedMessage) bool {
	return a.ID == b.ID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.ClientMessageID == b.ClientMessageID &&
		EqualPtr(a.Source, b.Source) &&
		EqualPtr(a.TurnStallMinutes, b.TurnStallMinutes) &&
		a.Spoken == b.Spoken &&
		a.GoOn == b.GoOn &&
		a.SentFor == b.SentFor &&
		a.Automation == b.Automation
}

func EqualLaterMessage(a, b protocol.LaterMessage) bool {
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

func EqualQuestionRequest(a, b protocol.SessionQuestionRequest) bool {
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

func EqualBackgroundWorkItem(a, b protocol.BackgroundWorkItem) bool {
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

func EqualProviderSubagent(a, b protocol.ProviderSubagent) bool {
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
		a.Code == b.Code &&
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

func equalCardIssuePtr(a, b *protocol.BoardCardIssue) bool {
	if a == nil || b == nil {
		return a == b
	}
	return EqualTimePtr(a.ClosingSince, b.ClosingSince) &&
		a.Provider == b.Provider && a.Identifier == b.Identifier && a.Number == b.Number && a.URL == b.URL &&
		a.State == b.State && a.Closing == b.Closing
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
		a.ServerID == b.ServerID &&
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
		slices.EqualFunc(a.PendingQuestions, b.PendingQuestions, EqualQuestionRequest) &&
		slices.EqualFunc(a.QueuedMessages, b.QueuedMessages, EqualQueuedMessage) &&
		slices.EqualFunc(a.LaterMessages, b.LaterMessages, EqualLaterMessage) &&
		maps.Equal(a.Labels, b.Labels) &&
		equalAnyMap(a.ProviderOptions, b.ProviderOptions) &&
		a.Epoch == b.Epoch &&
		a.LastSequence == b.LastSequence &&
		a.Sequence == b.Sequence &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		EqualTimePtr(a.TurnStartedAt, b.TurnStartedAt) &&
		EqualPtr(a.CostBeforeTurn, b.CostBeforeTurn) &&
		EqualTimePtr(a.QuietSince, b.QuietSince) &&
		a.Activity == b.Activity &&
		slices.Equal(a.EndedWork, b.EndedWork) &&
		slices.EqualFunc(a.BackgroundWork, b.BackgroundWork, EqualBackgroundWorkItem) &&
		slices.EqualFunc(a.ProviderSubagents, b.ProviderSubagents, EqualProviderSubagent) &&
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
		EqualQuestionRequest(a.Question, b.Question) &&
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

func EqualBot(a, b protocol.Bot) bool {
	return a.ID == b.ID &&
		a.Handle == b.Handle &&
		a.Name == b.Name &&
		a.Purpose == b.Purpose &&
		a.Mascot == b.Mascot &&
		a.AvatarColor == b.AvatarColor &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.PermissionMode == b.PermissionMode &&
		a.Paused == b.Paused &&
		a.IsPrimary == b.IsPrimary &&
		a.HadPerson == b.HadPerson &&
		a.DefaultAgent == b.DefaultAgent &&
		a.HostMade == b.HostMade &&
		a.PermissionModeChosen == b.PermissionModeChosen &&
		a.TemplateID == b.TemplateID &&
		a.Dir == b.Dir &&
		a.HomeSessionID == b.HomeSessionID &&
		a.LookAroundEnabled == b.LookAroundEnabled &&
		a.LookAroundHours == b.LookAroundHours &&
		a.MemoryUpkeep == b.MemoryUpkeep &&
		EqualTimePtr(a.LastLookAroundAt, b.LastLookAroundAt) &&
		EqualTimePtr(a.LastMemoryUpkeepAt, b.LastMemoryUpkeepAt) &&
		a.NeedsYouCount == b.NeedsYouCount &&
		a.WaitingOn == b.WaitingOn &&
		a.OpenItemsCount == b.OpenItemsCount &&
		a.OpenSuggestions == b.OpenSuggestions &&
		a.ActiveWorkers == b.ActiveWorkers &&
		a.Order == b.Order &&
		a.Held.Address == b.Held.Address &&
		a.Held.Source == b.Held.Source &&
		EqualTime(a.Held.At, b.Held.At) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotGroup(a, b protocol.BotGroup) bool {
	return a.ID == b.ID && a.ProjectKey() == b.ProjectKey() &&
		a.Name == b.Name &&
		a.Description == b.Description &&
		slices.Equal(a.MemberBotIDs, b.MemberBotIDs) &&
		a.RoutingMode == b.RoutingMode &&
		a.LeadBotID == b.LeadBotID &&
		a.MaxAutoHops == b.MaxAutoHops &&
		a.DisableAutoHandoff == b.DisableAutoHandoff &&
		a.ReadOnly == b.ReadOnly &&
		a.Dir == b.Dir &&
		maps.Equal(a.MemberSessions, b.MemberSessions) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalScheduleHookPtr(a, b *protocol.ScheduleHook) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalScheduleDeferralPtr(a, b *protocol.ScheduleDeferral) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Count == b.Count &&
		a.LastReason == b.LastReason &&
		EqualTime(a.Since, b.Since) &&
		EqualTime(a.RetryAt, b.RetryAt)
}

func equalScheduleWebhookPtr(a, b *protocol.ScheduleWebhookTrigger) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.EndpointID == b.EndpointID &&
		a.Preset == b.Preset &&
		a.MaxRuns == b.MaxRuns &&
		a.Dispatched == b.Dispatched &&
		slices.Equal(a.Events, b.Events)
}

func equalSchedulePRTriggerPtr(a, b *protocol.SchedulePRTrigger) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalScheduleTroublePtr(a, b *protocol.ScheduleTrouble) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.RunID == b.RunID &&
		a.Status == b.Status &&
		a.Error == b.Error &&
		EqualTime(a.At, b.At)
}

func EqualSchedule(a, b protocol.Schedule) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Cron == b.Cron &&
		a.BotID == b.BotID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Cwd == b.Cwd &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Mode == b.Mode &&
		a.Prompt == b.Prompt &&
		a.PromptBy == b.PromptBy &&
		a.Paused == b.Paused &&
		a.IsHeartbeat == b.IsHeartbeat &&
		EqualTimePtr(a.LastRunAt, b.LastRunAt) &&
		EqualTimePtr(a.NextRunAt, b.NextRunAt) &&
		a.LastStatus == b.LastStatus &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		a.EveryMs == b.EveryMs &&
		EqualTimePtr(a.At, b.At) &&
		a.TimeLimitMinutes == b.TimeLimitMinutes &&
		a.Timezone == b.Timezone &&
		a.TargetSessionID == b.TargetSessionID &&
		a.ThinkingOption == b.ThinkingOption &&
		a.ProfileID == b.ProfileID &&
		a.Isolation == b.Isolation &&
		a.ArchiveOnFinish == b.ArchiveOnFinish &&
		a.KeepSession == b.KeepSession &&
		a.KeptSessionID == b.KeptSessionID &&
		a.MaxRuns == b.MaxRuns &&
		EqualTimePtr(a.ExpiresAt, b.ExpiresAt) &&
		a.RunCount == b.RunCount &&
		a.Until == b.Until &&
		a.Completed == b.Completed &&
		equalScheduleHookPtr(a.PreRun, b.PreRun) &&
		a.Silent == b.Silent &&
		equalScheduleDeferralPtr(a.Deferred, b.Deferred) &&
		equalScheduleWebhookPtr(a.Webhook, b.Webhook) &&
		equalSchedulePRTriggerPtr(a.PRTrigger, b.PRTrigger) &&
		a.DeliverTo == b.DeliverTo &&
		equalScheduleTroublePtr(a.Trouble, b.Trouble)
}

func EqualTerminalTab(a, b TerminalTab) bool {
	return a.ID == b.ID &&
		a.Active == b.Active &&
		a.Title == b.Title &&
		slices.EqualFunc(a.Terminals, b.Terminals, EqualTerminalInfo)
}

func EqualStudioEmployeePtr(a, b *protocol.StudioEmployee) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Level == b.Level &&
		a.Upper == b.Upper &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.ID == b.ID &&
		a.Name == b.Name &&
		a.Room == b.Room &&
		a.Skill == b.Skill &&
		a.Seat == b.Seat &&
		a.Look == b.Look &&
		a.OffDuty == b.OffDuty &&
		EqualTime(a.HiredAt, b.HiredAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualHomeDispatch(a, b HomeDispatch) bool {
	return a.BotModelOverride == b.BotModelOverride &&
		a.BotID == b.BotID &&
		slices.Equal(a.Rules, b.Rules) &&
		slices.Equal(a.Attachments, b.Attachments) &&
		a.Key == b.Key &&
		a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.ProjectID == b.ProjectID &&
		a.ProjectName == b.ProjectName &&
		a.Path == b.Path &&
		a.Text == b.Text &&
		a.Task == b.Task &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Mode == b.Mode &&
		a.Thinking == b.Thinking &&
		a.Worktree == b.Worktree &&
		a.Failed == b.Failed &&
		a.Automatic == b.Automatic &&
		a.Target == b.Target &&
		a.Count == b.Count &&
		a.BaseWorkspaceID == b.BaseWorkspaceID &&
		a.BaseBranch == b.BaseBranch &&
		a.BaseTitle == b.BaseTitle &&
		a.Revision == b.Revision &&
		a.Stage == b.Stage &&
		a.Error == b.Error &&
		a.Code == b.Code &&
		slices.Equal(a.Failures, b.Failures)
}

func EqualProject(a, b protocol.Project) bool {
	if a.ID != b.ID ||
		a.Name != b.Name ||
		a.Path != b.Path ||
		a.IsGitRepo != b.IsGitRepo ||
		a.DefaultBranch != b.DefaultBranch ||
		a.RemoteURL != b.RemoteURL ||
		a.IconColor != b.IconColor ||
		a.CustomIcon != b.CustomIcon ||
		a.WorktreeSetup != b.WorktreeSetup ||
		a.Sequence != b.Sequence ||
		!EqualTime(a.CreatedAt, b.CreatedAt) ||
		!EqualTime(a.UpdatedAt, b.UpdatedAt) ||
		!slices.Equal(a.AllowedSetupHashes, b.AllowedSetupHashes) ||
		!slices.Equal(a.SharedPaths, b.SharedPaths) ||
		a.ShipMode != b.ShipMode ||
		a.ShipPrompt != b.ShipPrompt ||
		a.Agent != b.Agent {
		return false
	}
	if !slices.EqualFunc(a.Scripts, b.Scripts, EqualScriptConfig) {
		return false
	}
	return EqualProjectWorkspaceCleanupPtr(a.Cleanup, b.Cleanup)
}

func EqualHomeProject(a, b HomeProject) bool {
	return EqualProject(a.Project, b.Project) &&
		a.Pinned == b.Pinned &&
		a.Draft == b.Draft &&
		a.Branch == b.Branch &&
		a.Owner == b.Owner &&
		a.Host == b.Host &&
		EqualTime(a.Latest, b.Latest) &&
		EqualCheckoutStatusPtr(a.Checkout, b.Checkout)
}

func EqualHomeProjectGroup(a, b HomeProjectGroup) bool {
	return a.Key == b.Key &&
		a.Owner == b.Owner &&
		slices.EqualFunc(a.Items, b.Items, EqualHomeProject)
}

func EqualUsageSnapshot(a, b protocol.UsageSnapshot) bool {
	return a.Provider == b.Provider &&
		a.Label == b.Label &&
		a.Status == b.Status &&
		a.Plan == b.Plan &&
		a.UsedPercent == b.UsedPercent &&
		a.CostUSD == b.CostUSD &&
		a.CostUnknown == b.CostUnknown &&
		a.AccountCost == b.AccountCost &&
		a.InputTokens == b.InputTokens &&
		a.OutputToken == b.OutputToken &&
		a.Sessions == b.Sessions &&
		a.ResetAt == b.ResetAt &&
		a.Error == b.Error &&
		a.ErrorCode == b.ErrorCode &&
		EqualTime(a.FetchedAt, b.FetchedAt) &&
		slices.Equal(a.Metrics, b.Metrics)
}

func EqualBoardCard(a, b protocol.BoardCard) bool {
	return EqualPtr(a.Publication, b.Publication) && a.ID == b.ID &&
		a.Key == b.Key &&
		a.BoardID == b.BoardID &&
		a.Title == b.Title &&
		a.Prompt == b.Prompt &&
		slices.Equal(a.Attachments, b.Attachments) &&
		a.Status == b.Status &&
		a.Order == b.Order &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.ModeID == b.ModeID &&
		a.ThinkingOptionID == b.ThinkingOptionID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.SessionID == b.SessionID &&
		a.LastMessage == b.LastMessage &&
		a.Error == b.Error &&
		a.NeedsYou == b.NeedsYou &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		EqualTimePtr(a.StartedAt, b.StartedAt) &&
		EqualTimePtr(a.FinishedAt, b.FinishedAt) &&
		EqualPtr(a.Issue, b.Issue) &&
		EqualPtr(a.Item, b.Item) &&
		a.ByHand == b.ByHand &&
		a.OpeningIssue == b.OpeningIssue
}

func EqualBotItemComment(a, b protocol.BotItemComment) bool {
	return a.ID == b.ID &&
		a.AuthorType == b.AuthorType &&
		a.AuthorName == b.AuthorName &&
		a.Body == b.Body &&
		EqualTime(a.CreatedAt, b.CreatedAt)
}

func EqualBotItem(a, b protocol.BotItem) bool {
	if a.ID != b.ID ||
		a.Number != b.Number ||
		a.BotID != b.BotID ||
		a.GroupID != b.GroupID ||
		a.Title != b.Title ||
		a.Summary != b.Summary ||
		a.Status != b.Status ||
		a.WaitReason != b.WaitReason ||
		a.AssigneeType != b.AssigneeType ||
		a.AssigneeID != b.AssigneeID ||
		a.SessionID != b.SessionID ||
		a.WorkspaceID != b.WorkspaceID ||
		!slices.Equal(a.SuggestedReplies, b.SuggestedReplies) ||
		!slices.Equal(a.Links, b.Links) ||
		!slices.EqualFunc(a.Comments, b.Comments, EqualBotItemComment) ||
		a.Source != b.Source ||
		a.AskedBy != b.AskedBy ||
		(a.Help == nil) != (b.Help == nil) ||
		a.Help != nil && *a.Help != *b.Help ||
		!EqualTime(a.CreatedAt, b.CreatedAt) ||
		!EqualTime(a.UpdatedAt, b.UpdatedAt) {
		return false
	}
	return EqualStudioMissionPtr(a.Studio, b.Studio)
}

func EqualBotGroupMessage(a, b protocol.BotGroupMessage) bool {
	return a.ID == b.ID &&
		a.GroupID == b.GroupID &&
		a.SenderType == b.SenderType &&
		a.SenderID == b.SenderID &&
		a.SenderHandle == b.SenderHandle &&
		a.SenderName == b.SenderName &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Content == b.Content &&
		slices.Equal(a.Mentions, b.Mentions) &&
		a.SessionID == b.SessionID &&
		a.ItemID == b.ItemID &&
		a.ReplyToID == b.ReplyToID &&
		a.ReplyToSender == b.ReplyToSender &&
		a.ReplyToSnippet == b.ReplyToSnippet &&
		a.Hop == b.Hop &&
		a.IsError == b.IsError &&
		EqualTime(a.CreatedAt, b.CreatedAt)
}

func EqualBotSuggestion(a, b protocol.BotSuggestion) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Title == b.Title &&
		a.Reason == b.Reason &&
		a.ActionPrompt == b.ActionPrompt &&
		a.Status == b.Status &&
		a.ItemID == b.ItemID &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotConnector(a, b protocol.BotConnector) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Kind == b.Kind &&
		a.Enabled == b.Enabled &&
		a.AccountLabel == b.AccountLabel &&
		a.ChannelOrRepo == b.ChannelOrRepo &&
		a.HowToAsk == b.HowToAsk &&
		a.WebhookURL == b.WebhookURL &&
		a.WebhookKeyHint == b.WebhookKeyHint &&
		a.SigningEnabled == b.SigningEnabled &&
		a.AppID == b.AppID &&
		a.SigningSecret == b.SigningSecret &&
		maps.Equal(a.Config, b.Config) &&
		a.Problem == b.Problem &&
		slices.Equal(a.Refused, b.Refused) &&
		a.OpenURL == b.OpenURL &&
		a.ProjectID == b.ProjectID &&
		a.Prompt == b.Prompt &&
		a.DefaultProjectID == b.DefaultProjectID &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualBotAccessRule(a, b protocol.BotAccessRule) bool {
	return a.ID == b.ID &&
		a.BotID == b.BotID &&
		a.Source == b.Source &&
		a.Principal == b.Principal &&
		a.DisplayName == b.DisplayName &&
		a.MayDecide == b.MayDecide &&
		a.Reach == b.Reach &&
		EqualTime(a.AddedAt, b.AddedAt)
}

func EqualControlRequest(a, b ControlRequest) bool {
	return a.Key == b.Key &&
		a.Row == b.Row &&
		a.Kind == b.Kind &&
		EqualSlotCard(a.Card, b.Card) &&
		EqualBotItem(a.Mission, b.Mission) &&
		EqualTime(a.Since, b.Since)
}

func EqualControlRow(a, b ControlRow) bool {
	return a.Key == b.Key &&
		a.Owner == b.Owner &&
		a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.Offline == b.Offline &&
		EqualWorkspace(a.Workspace, b.Workspace) &&
		EqualSessionSnapshot(a.Session, b.Session) &&
		EqualBotItem(a.Mission, b.Mission) &&
		EqualBot(a.Bot, b.Bot) &&
		EqualStudioEmployeePtr(&a.Staff, &b.Staff) &&
		a.Kind == b.Kind &&
		a.Status == b.Status &&
		slices.EqualFunc(a.Requests, b.Requests, EqualControlRequest) &&
		EqualTime(a.At, b.At) &&
		a.Queued == b.Queued
}

func equalToolCallDetailPtr(a, b *protocol.ToolCallDetail) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Type == b.Type &&
		a.Command == b.Command &&
		a.Cwd == b.Cwd &&
		EqualPtr(a.ExitCode, b.ExitCode) &&
		a.Output == b.Output &&
		a.FilePath == b.FilePath &&
		a.OldString == b.OldString &&
		a.NewString == b.NewString &&
		a.Content == b.Content &&
		a.Query == b.Query &&
		a.URL == b.URL &&
		a.SubAgentID == b.SubAgentID &&
		a.Description == b.Description &&
		slices.Equal(a.Pictures, b.Pictures) &&
		EqualPtr(a.Writing, b.Writing) &&
		equalAnyMap(a.RawInput, b.RawInput)
}

func equalTurnStallPtr(a, b *protocol.TurnStall) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Minutes == b.Minutes && slices.Equal(a.InFlightTools, b.InFlightTools)
}

func equalRestackPtr(a, b *protocol.Restack) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.SessionID == b.SessionID &&
		a.MessageID == b.MessageID &&
		a.Cwd == b.Cwd &&
		a.Branch == b.Branch &&
		a.Base == b.Base &&
		a.MergeBase == b.MergeBase &&
		a.OldHead == b.OldHead &&
		a.OldTree == b.OldTree &&
		a.BackupRef == b.BackupRef &&
		a.OldCommits == b.OldCommits &&
		a.NewCommits == b.NewCommits &&
		a.NewHead == b.NewHead &&
		a.Pushed == b.Pushed &&
		a.Status == b.Status &&
		slices.Equal(a.Files, b.Files) &&
		a.TurnID == b.TurnID &&
		a.RowSequence == b.RowSequence &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func EqualTimelineItem(a, b protocol.TimelineItem) bool {
	return a.Type == b.Type &&
		a.ID == b.ID &&
		a.TurnID == b.TurnID &&
		a.ProviderMessageID == b.ProviderMessageID &&
		a.Text == b.Text &&
		slices.Equal(a.Attachments, b.Attachments) &&
		a.CallID == b.CallID &&
		a.ToolName == b.ToolName &&
		a.ToolStatus == b.ToolStatus &&
		equalToolCallDetailPtr(a.Detail, b.Detail) &&
		slices.Equal(a.Todos, b.Todos) &&
		a.ErrorCode == b.ErrorCode &&
		equalTurnStallPtr(a.Stall, b.Stall) &&
		EqualPtr(a.Repeat, b.Repeat) &&
		EqualPtr(a.Limit, b.Limit) &&
		EqualPtr(a.Retry, b.Retry) &&
		EqualPtr(a.RemoteStop, b.RemoteStop) &&
		EqualPtr(a.RemoteRuns, b.RemoteRuns) &&
		EqualPtr(a.ChatAnswer, b.ChatAnswer) &&
		a.Severity == b.Severity &&
		a.FromProvider == b.FromProvider &&
		a.ToProvider == b.ToProvider &&
		a.CheckpointRef == b.CheckpointRef &&
		a.EndCheckpointRef == b.EndCheckpointRef &&
		EqualPtr(a.TurnDiff, b.TurnDiff) &&
		a.TurnDurationMs == b.TurnDurationMs &&
		a.TurnToolCalls == b.TurnToolCalls &&
		a.TurnModel == b.TurnModel &&
		EqualPtr(a.TurnUsage, b.TurnUsage) &&
		a.Streaming == b.Streaming &&
		a.GoOn == b.GoOn &&
		a.ByUser == b.ByUser &&
		a.SentFor == b.SentFor &&
		a.PluginID == b.PluginID &&
		a.Title == b.Title &&
		equalAnyMap(a.PluginData, b.PluginData) &&
		a.VisualID == b.VisualID &&
		a.VisualHeight == b.VisualHeight &&
		EqualPtr(a.Goal, b.Goal) &&
		EqualPtr(a.AutoReview, b.AutoReview) &&
		EqualPtr(a.Compaction, b.Compaction) &&
		EqualPtr(a.Cancel, b.Cancel) &&
		equalRestackPtr(a.Restack, b.Restack) &&
		EqualPtr(a.Handover, b.Handover) &&
		a.Interrupted == b.Interrupted &&
		equalAskedPtr(a.Asked, b.Asked)
}

func EqualTimelineRow(a, b protocol.TimelineRow) bool {
	return a.SessionID == b.SessionID &&
		a.Epoch == b.Epoch &&
		a.Sequence == b.Sequence &&
		a.Retired == b.Retired &&
		EqualTime(a.Timestamp, b.Timestamp) &&
		EqualTimelineItem(a.Item, b.Item)
}

func EqualSidebarSection(a, b SidebarSection) bool {
	return a.Kind == b.Kind &&
		a.Key == b.Key &&
		a.Name == b.Name &&
		a.ProjectID == b.ProjectID &&
		(a.Depth == nil) == (b.Depth == nil) &&
		(a.Children == nil) == (b.Children == nil) &&
		maps.Equal(a.Depth, b.Depth) &&
		maps.Equal(a.Children, b.Children) &&
		slices.EqualFunc(a.Workspaces, b.Workspaces, EqualWorkspace)
}

func EqualHostWorkspace(a, b HostWorkspace) bool {
	return a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.HostColor == b.HostColor &&
		a.ServerID == b.ServerID &&
		EqualWorkspace(a.Workspace, b.Workspace)
}

func EqualHostGroup(a, b HostGroup) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Color == b.Color &&
		a.Offline == b.Offline &&
		slices.EqualFunc(a.Workspaces, b.Workspaces, EqualHostWorkspace)
}

func EqualOpenFileTab(a, b OpenFileTab) bool {
	return a.Path == b.Path &&
		a.Size == b.Size &&
		a.Language == b.Language &&
		a.Content == b.Content &&
		a.Original == b.Original &&
		a.Revision == b.Revision &&
		a.Kind == b.Kind &&
		a.Binary == b.Binary &&
		a.Whole == b.Whole &&
		bytes.Equal(a.Data, b.Data) &&
		a.DataError == b.DataError &&
		a.SubscriptionID == b.SubscriptionID &&
		a.DiskState == b.DiskState &&
		a.DiskRevision == b.DiskRevision &&
		EqualTime(a.OfflineAt, b.OfflineAt)
}

func EqualTerminalInfo(a, b protocol.TerminalInfo) bool {
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Title == b.Title &&
		a.Cwd == b.Cwd &&
		a.Shell == b.Shell &&
		a.Rows == b.Rows &&
		a.Cols == b.Cols &&
		a.Slot == b.Slot &&
		a.Active == b.Active &&
		a.Busy == b.Busy &&
		EqualPtr(a.ExitCode, b.ExitCode) &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualPtr(a.Activity, b.Activity) &&
		a.CommandRunning == b.CommandRunning &&
		a.ProfileID == b.ProfileID &&
		a.Named == b.Named
}

func EqualOutboxEntry(a, b OutboxEntry) bool {
	if a.ID != b.ID || a.BotID != b.BotID ||
		a.SessionID != b.SessionID ||
		a.WorkspaceID != b.WorkspaceID ||
		a.Text != b.Text ||
		a.Background != b.Background ||
		a.Steer != b.Steer ||
		!slices.Equal(a.Attachments, b.Attachments) ||
		!slices.Equal(a.Files, b.Files) ||
		!EqualTime(a.CreatedAt, b.CreatedAt) {
		return false
	}
	return EqualSessionConfigPtr(a.Config, b.Config)
}

func EqualScriptStatus(a, b protocol.ScriptStatus) bool {
	return a.ScriptID == b.ScriptID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Cwd == b.Cwd &&
		a.Name == b.Name &&
		a.Command == b.Command &&
		a.Running == b.Running &&
		a.Healthy == b.Healthy &&
		a.PID == b.PID &&
		a.Port == b.Port &&
		EqualPtr(a.ExitCode, b.ExitCode) &&
		a.OutputTail == b.OutputTail &&
		EqualTimePtr(a.StartedAt, b.StartedAt) &&
		a.Health == b.Health &&
		a.Service == b.Service
}

func EqualFileEntry(a, b protocol.FileEntry) bool {
	return a.Name == b.Name &&
		a.Path == b.Path &&
		a.Extra == b.Extra &&
		a.Link == b.Link &&
		a.IsDir == b.IsDir &&
		a.Size == b.Size &&
		a.GitState == b.GitState &&
		EqualTime(a.ModTime, b.ModTime)
}

func EqualTurnDiff(a, b TurnDiff) bool {
	return a.TurnID == b.TurnID &&
		a.Number == b.Number &&
		a.PromptSeq == b.PromptSeq &&
		a.Prompt == b.Prompt &&
		a.FromRef == b.FromRef &&
		a.ToRef == b.ToRef &&
		EqualPtr(a.Stat, b.Stat)
}

func equalReviewNote(a, b protocol.ReviewNote) bool {
	return a.ID == b.ID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.File == b.File &&
		a.StartLine == b.StartLine &&
		a.EndLine == b.EndLine &&
		a.Side == b.Side &&
		a.Body == b.Body &&
		a.Resolved == b.Resolved &&
		EqualTime(a.SentAt, b.SentAt) &&
		a.AnchorText == b.AnchorText &&
		a.Outdated == b.Outdated &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		a.ReviewID == b.ReviewID &&
		a.AuthorSessionID == b.AuthorSessionID &&
		a.SessionID == b.SessionID &&
		a.Severity == b.Severity &&
		a.Check == b.Check
}

func equalPRTimelineItem(a, b protocol.PRTimelineItem) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Author == b.Author &&
		a.Body == b.Body &&
		a.URL == b.URL &&
		EqualTime(a.CreatedAt, b.CreatedAt) &&
		a.ReviewState == b.ReviewState &&
		a.ReviewID == b.ReviewID &&
		a.ThreadID == b.ThreadID &&
		a.Path == b.Path &&
		a.Line == b.Line &&
		a.StartLine == b.StartLine &&
		a.IsResolved == b.IsResolved &&
		a.IsOutdated == b.IsOutdated
}

func equalPRThread(a, b protocol.PRThread) bool {
	return a.ID == b.ID &&
		a.Path == b.Path &&
		a.Line == b.Line &&
		a.StartLine == b.StartLine &&
		a.IsResolved == b.IsResolved &&
		a.IsOutdated == b.IsOutdated &&
		slices.EqualFunc(a.Comments, b.Comments, equalPRTimelineItem)
}

func EqualReviewComment(a, b ReviewComment) bool {
	if a.Note != b.Note {
		if a.Note == nil || b.Note == nil || !equalReviewNote(*a.Note, *b.Note) {
			return false
		}
	}
	if a.Thread != b.Thread {
		if a.Thread == nil || b.Thread == nil || !equalPRThread(*a.Thread, *b.Thread) {
			return false
		}
	}
	return true
}

func equalAskedPtr(a, b *protocol.AskedQuestion) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ID == b.ID && a.Kind == b.Kind && a.Title == b.Title && a.Outcome == b.Outcome && a.Notes == b.Notes &&
		slices.EqualFunc(a.Items, b.Items, func(a, b protocol.AskedItem) bool {
			return a.Header == b.Header && a.Question == b.Question && a.Answer == b.Answer && a.Secret == b.Secret && slices.Equal(a.Options, b.Options)
		})
}

// EqualShownRow is EqualTimelineRow for the rows the chat shows, which most often are the same ones as before. An entry that shows no row has nil.
func EqualShownRow(a, b *protocol.TimelineRow) bool {
	return a == b || a != nil && b != nil && EqualTimelineRow(*a, *b)
}

func EqualScriptConfig(a, b protocol.ScriptConfig) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Command == b.Command &&
		a.Cwd == b.Cwd &&
		maps.Equal(a.Env, b.Env) &&
		a.AutoStart == b.AutoStart &&
		a.HealthURL == b.HealthURL &&
		a.ServicePort == b.ServicePort &&
		a.Type == b.Type
}

func EqualProjectWorkspaceCleanupPtr(a, b *protocol.ProjectWorkspaceCleanup) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Mode == b.Mode && EqualPtr(a.Rules, b.Rules)
}

func equalStudioCheckResult(a, b protocol.StudioCheckResult) bool {
	return EqualTime(a.FinishedAt, b.FinishedAt) && a.Passed == b.Passed
}

func equalStudioHandoffPtr(a, b *protocol.StudioHandoff) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Branch == b.Branch &&
		a.Commit == b.Commit &&
		a.WorkspaceID == b.WorkspaceID &&
		EqualTime(a.At, b.At) &&
		a.ChangeRequest == b.ChangeRequest &&
		a.ChangeRequestStatus == b.ChangeRequestStatus &&
		a.ChangeRequestError == b.ChangeRequestError
}

func equalStudioAction(a, b protocol.StudioAction) bool {
	return a.ID == b.ID &&
		a.Department == b.Department &&
		a.Command == b.Command &&
		a.Reason == b.Reason &&
		a.Status == b.Status &&
		EqualPtr(a.ExitCode, b.ExitCode) &&
		a.Output == b.Output &&
		EqualTimePtr(a.At, b.At)
}

func equalStudioTask(a, b protocol.StudioTask) bool {
	return a.Department == b.Department &&
		a.Proposal == b.Proposal &&
		a.Lead == b.Lead &&
		a.Reviewer == b.Reviewer &&
		a.PeerReview == b.PeerReview &&
		a.Title == b.Title &&
		slices.Equal(a.DependsOn, b.DependsOn) &&
		a.Status == b.Status &&
		a.EmployeeID == b.EmployeeID &&
		a.SessionID == b.SessionID &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Branch == b.Branch &&
		a.Base == b.Base &&
		a.Result == b.Result &&
		a.Report == b.Report &&
		a.Failure == b.Failure
}

func equalStudioQualityRound(a, b protocol.StudioQualityRound) bool {
	return a.Tree == b.Tree &&
		a.Playtest == b.Playtest &&
		slices.Equal(a.Frames, b.Frames) &&
		slices.Equal(a.Verdicts, b.Verdicts) &&
		a.Failure == b.Failure
}

func equalStudioReleaseTestPtr(a, b *protocol.StudioReleaseTest) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.SHA256 == b.SHA256 &&
		a.Playtest == b.Playtest &&
		slices.Equal(a.Frames, b.Frames)
}

func equalStudioEvidencePtr(a, b *protocol.StudioEvidence) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return equalStudioReleaseTestPtr(a.ReleaseTest, b.ReleaseTest) &&
		slices.Equal(a.Paths, b.Paths) &&
		a.Checkpoint == b.Checkpoint &&
		a.Tree == b.Tree &&
		a.Diff == b.Diff &&
		EqualTime(a.FinishedAt, b.FinishedAt) &&
		a.DurationMS == b.DurationMS &&
		EqualPtr(a.ExitCode, b.ExitCode) &&
		a.Output == b.Output &&
		a.Failure == b.Failure
}

func equalStudioCharge(a, b protocol.StudioCharge) bool {
	return a.SessionID == b.SessionID &&
		a.Model == b.Model &&
		a.Provider == b.Provider &&
		a.ElapsedMS == b.ElapsedMS &&
		a.Tokens == b.Tokens &&
		a.Failed == b.Failed &&
		EqualTime(a.At, b.At) &&
		a.USD == b.USD
}

func equalStudioHire(a, b protocol.StudioHire) bool {
	return slices.Equal(a.DependsOn, b.DependsOn) &&
		a.Group == b.Group &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.EmployeeID == b.EmployeeID &&
		a.Name == b.Name &&
		a.Skill == b.Skill &&
		a.Department == b.Department &&
		a.Role == b.Role &&
		a.Task == b.Task &&
		a.SessionID == b.SessionID &&
		a.Report == b.Report
}

func EqualStudioMissionPtr(a, b *protocol.StudioMission) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ManagerEscalated == b.ManagerEscalated &&
		a.StrategyTree == b.StrategyTree &&
		EqualPtr(a.Mandate, b.Mandate) &&
		EqualPtr(a.Strategy, b.Strategy) &&
		a.StrategyUsed == b.StrategyUsed &&
		a.NextCycle == b.NextCycle &&
		a.OwnerReview == b.OwnerReview &&
		a.ResumeTree == b.ResumeTree &&
		slices.EqualFunc(a.PastChecks, b.PastChecks, equalStudioCheckResult) &&
		a.ManagerID == b.ManagerID &&
		a.Decision == b.Decision &&
		a.DecisionReason == b.DecisionReason &&
		a.ReworkReason == b.ReworkReason &&
		a.RepairsUsed == b.RepairsUsed &&
		a.Repairs == b.Repairs &&
		a.ManagerProvider == b.ManagerProvider &&
		a.ManagerModel == b.ManagerModel &&
		a.Fallback == b.Fallback &&
		a.AutoRelease == b.AutoRelease &&
		a.Signals == b.Signals &&
		a.SignalReport == b.SignalReport &&
		equalStudioHandoffPtr(a.Handoff, b.Handoff) &&
		a.TurnMinutes == b.TurnMinutes &&
		a.CheckMinutes == b.CheckMinutes &&
		EqualTimePtr(a.WatchedAt, b.WatchedAt) &&
		slices.EqualFunc(a.Actions, b.Actions, equalStudioAction) &&
		a.QueuePermission == b.QueuePermission &&
		a.PriorUSD == b.PriorUSD &&
		a.PriorTurns == b.PriorTurns &&
		a.MaxTurns == b.MaxTurns &&
		a.Cycle == b.Cycle &&
		a.Stage == b.Stage &&
		a.CheckpointReady == b.CheckpointReady &&
		a.Priority == b.Priority &&
		a.AutoResume == b.AutoResume &&
		a.Recoveries == b.Recoveries &&
		EqualTimePtr(a.QueuedAt, b.QueuedAt) &&
		EqualTimePtr(a.StartedAt, b.StartedAt) &&
		a.Minutes == b.Minutes &&
		slices.Equal(a.Resources, b.Resources) &&
		a.Kickoff == b.Kickoff &&
		a.Level == b.Level &&
		a.StartCheckpoint == b.StartCheckpoint &&
		maps.Equal(a.Restored, b.Restored) &&
		a.RosterRevision == b.RosterRevision &&
		a.BudgetUSD == b.BudgetUSD &&
		a.Quotas == b.Quotas &&
		a.Upper == b.Upper &&
		slices.EqualFunc(a.Tasks, b.Tasks, equalStudioTask) &&
		a.BaseTree == b.BaseTree &&
		a.QualityCheck == b.QualityCheck &&
		slices.EqualFunc(a.QualityRounds, b.QualityRounds, equalStudioQualityRound) &&
		a.Check == b.Check &&
		equalStudioEvidencePtr(a.Evidence, b.Evidence) &&
		a.Model == b.Model &&
		a.Kind == b.Kind &&
		a.Language == b.Language &&
		a.Delivery == b.Delivery &&
		a.Swarm == b.Swarm &&
		a.NativeSwarm == b.NativeSwarm &&
		a.Parallelism == b.Parallelism &&
		slices.Equal(a.Steps, b.Steps) &&
		a.Room == b.Room &&
		a.ProjectID == b.ProjectID &&
		a.Previous == b.Previous &&
		a.Criteria == b.Criteria &&
		a.Feedback == b.Feedback &&
		a.Seats == b.Seats &&
		a.Lead == b.Lead &&
		a.Provider == b.Provider &&
		a.Phase == b.Phase &&
		a.ActiveID == b.ActiveID &&
		slices.EqualFunc(a.Charges, b.Charges, equalStudioCharge) &&
		slices.EqualFunc(a.Hires, b.Hires, equalStudioHire)
}

func equalMcpServerConfig(a, b protocol.McpServerConfig) bool {
	return a.Type == b.Type &&
		a.Command == b.Command &&
		slices.Equal(a.Args, b.Args) &&
		maps.Equal(a.Env, b.Env) &&
		a.URL == b.URL &&
		maps.Equal(a.Headers, b.Headers) &&
		a.AlwaysLoad == b.AlwaysLoad
}

func EqualSessionConfigPtr(a, b *protocol.SessionConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.BotModelOverride == b.BotModelOverride &&
		slices.Equal(a.Rules, b.Rules) &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.Mode == b.Mode &&
		a.ModeDropped == b.ModeDropped &&
		a.ThinkingOption == b.ThinkingOption &&
		a.Title == b.Title &&
		a.TitleSource == b.TitleSource &&
		a.SystemPrompt == b.SystemPrompt &&
		maps.EqualFunc(a.McpServers, b.McpServers, equalMcpServerConfig) &&
		a.InjectKajiTools == b.InjectKajiTools &&
		a.ParentSessionID == b.ParentSessionID &&
		maps.Equal(a.Labels, b.Labels) &&
		equalAnyMap(a.ProviderOptions, b.ProviderOptions) &&
		slices.Equal(a.RequiredTools, b.RequiredTools) &&
		a.RequireKubeconfig == b.RequireKubeconfig &&
		maps.Equal(a.Env, b.Env) &&
		a.ProfileID == b.ProfileID &&
		a.NoRules == b.NoRules &&
		a.StartedBy == b.StartedBy
}
