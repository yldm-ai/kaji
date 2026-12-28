package workspace

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/ui/commitgraph"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalTime(a, b time.Time) bool {
	return a == b || a.Equal(b)
}

func equalTimePtr(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return equalTime(*a, *b)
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
		equalTime(a.Since, b.Since) &&
		equalTime(a.RetryAt, b.RetryAt)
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
		equalTime(a.At, b.At)
}

func equalSchedule(a, b protocol.Schedule) bool {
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
		a.Paused == b.Paused &&
		a.IsHeartbeat == b.IsHeartbeat &&
		equalTimePtr(a.LastRunAt, b.LastRunAt) &&
		equalTimePtr(a.NextRunAt, b.NextRunAt) &&
		a.LastStatus == b.LastStatus &&
		equalTime(a.CreatedAt, b.CreatedAt) &&
		equalTime(a.UpdatedAt, b.UpdatedAt) &&
		a.EveryMs == b.EveryMs &&
		equalTimePtr(a.At, b.At) &&
		a.TimeLimitMinutes == b.TimeLimitMinutes &&
		a.Timezone == b.Timezone &&
		a.TargetSessionID == b.TargetSessionID &&
		a.ThinkingOption == b.ThinkingOption &&
		a.ProfileID == b.ProfileID &&
		a.Isolation == b.Isolation &&
		a.ArchiveOnFinish == b.ArchiveOnFinish &&
		a.MaxRuns == b.MaxRuns &&
		equalTimePtr(a.ExpiresAt, b.ExpiresAt) &&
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

func equalSchedules(a, b []protocol.Schedule) bool {
	return slices.EqualFunc(a, b, equalSchedule)
}

func equalCommitGraphCommit(a, b commitgraph.Commit) bool {
	return a.Hash == b.Hash &&
		a.Short == b.Short &&
		a.Subject == b.Subject &&
		a.More == b.More &&
		a.Avatar == b.Avatar &&
		a.Author == b.Author &&
		equalTime(a.Date, b.Date) &&
		a.Head == b.Head &&
		slices.Equal(a.Parents, b.Parents) &&
		slices.Equal(a.Refs, b.Refs)
}

func equalCommitGraphCommits(a, b []commitgraph.Commit) bool {
	return slices.EqualFunc(a, b, equalCommitGraphCommit)
}

func equalTerminalTab(a, b state.TerminalTab) bool {
	return a.ID == b.ID &&
		a.Active == b.Active &&
		a.Title == b.Title &&
		slices.EqualFunc(a.Terminals, b.Terminals, workspace.EqualTerminalInfo)
}
