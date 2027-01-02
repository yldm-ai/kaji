package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Outbound event webhook: the daemon POSTs what its sessions and its machine do to one configured URL, so whoever manages the sessions does not poll for it.

// Event types of the outbound webhook. The turn events tell how one turn went; session.state and session.idle tell what the session does now, whatever caused it.
const (
	HookSessionStarted  = "session.started"  // a turn started
	HookSessionFinished = "session.finished" // a turn ended without an error, or was stopped
	HookSessionFailed   = "session.failed"   // a turn ended with an error
	HookSessionIdle     = "session.idle"     // the session has nothing left to do: no turn, no queued message and nothing it waits for
	HookSessionState    = "session.state"    // the session's state changed, to done too
	HookSessionProgress = "session.progress" // the session reported its progress, or its to-do list changed
	HookHostPressure    = "host.pressure"    // the machine ran short of CPU, memory or disk, the shortage changed, or it ended
	HookHostGC          = "host.gc"          // garbage collection freed disk space
	HookWorktreeCleanup = "worktree.cleanup" // the worktree of a merged pull request was removed, or stays and why

	HookPROpened          = "pr.opened"            // a pull request was opened, or opened again
	HookPRMerged          = "pr.merged"            // a pull request was merged, or a merge request of another forge that a session opened
	HookPRClosed          = "pr.closed"            // a pull request was closed without being merged
	HookPRReviewRequested = "pr.review_requested"  // somebody was asked for a review
	HookPRChecksFailed    = "pr.checks_failed"     // checks failed on the newest commit of an open pull request
	HookPRChecksPassed    = "pr.checks_passed"     // all checks of the newest commit of an open pull request ended, and none failed
	HookPRConflict        = "pr.conflict"          // an open pull request can no longer be merged without solving conflicts
	HookPRConflictSolved  = "pr.conflict_resolved" // it can be merged again
	HookPRReady           = "pr.ready_for_review"  // a draft became ready for review
	HookPRReviewComment   = "pr.review_comment"    // somebody reviewed or commented on the code of an open pull request
	HookPRBehind          = "pr.behind"            // the base branch got commits that an open pull request does not have
)

// PullRequestEventTypes lists the events of the watched GitHub repositories (PullRequestEventsConfig).
var PullRequestEventTypes = []string{HookPROpened, HookPRMerged, HookPRClosed, HookPRReviewRequested, HookPRChecksFailed, HookPRChecksPassed, HookPRConflict, HookPRConflictSolved, HookPRReady, HookPRReviewComment, HookPRBehind}

// EventWebhookTypes lists every event type of the outbound webhook.
var EventWebhookTypes = slices.Concat([]string{HookSessionCreated, HookSessionStarted, HookSessionFinished, HookSessionFailed, HookSessionIdle, HookSessionState, HookSessionPhase, HookSessionProgress, HookSessionQuestion, HookSessionPermission, HookSessionAnswered, HookSessionPromptCut, HookSessionArchived, HookHostPressure, HookHostGC, HookWorktreeCleanup}, PullRequestEventTypes, RolloutEventTypes, FleetEventTypes)

// Session states of session.state events. Unlike the state buckets of the sidebar they do not depend on what the user has read.
const (
	HookStateRunning      = "running"
	HookStateNeedsInput   = "needs_input"   // a permission or question is open: kaji permit ls or kaji question ls has it
	HookStateBlocked      = "blocked"       // between turns, after it said what it needs and nothing of it goes on; no request is open, and a message is the answer
	HookStateWaiting      = "waiting"       // between turns, waiting for its subagents, a command it left running, other sessions, a lock or the time of a later message
	HookStateWaitingInput = "waiting_input" // goes on only when someone says so: no message yet, a stopped goal, a limit it reached, a turn that was cut off, or a proposal
	HookStateWaitingReset = "waiting_reset" // continues by itself when the account's usage limit resets
	HookStateFailed       = "failed"
	HookStateDone         = "done"
	HookStateClosed       = "closed"
	HookStateArchived     = "archived"
)

// StateAsks reports whether a session in this state needs something from somebody: an answer to an open request, or what it is blocked by.
func StateAsks(state string) bool { return state == HookStateNeedsInput || state == HookStateBlocked }

// SessionHookState is the session's state as session.state events report it.
func SessionHookState(a SessionSnapshot) string {
	switch {
	case a.Archived:
		return HookStateArchived
	case SessionNeedsInput(a) && !leftOverAttention(a):
		return HookStateNeedsInput
	case inTurn(a):
		return HookStateRunning
	case a.Status == SessionStatusError && a.UsageLimit.WaitingForReset():
		return HookStateWaitingReset
	case a.Status == SessionStatusError:
		return HookStateFailed
	case a.Status != SessionStatusClosed && a.Progress.NeedsSince() != nil:
		if goesOnWithNeeds(a) {
			return HookStateWaiting
		}
		return HookStateBlocked
	case SessionWorking(a) || len(a.LaterMessages) > 0:
		return HookStateWaiting
	case waitsForInput(a):
		return HookStateWaitingInput
	case a.Status == SessionStatusClosed:
		return HookStateClosed
	case hasRunningCommand(a):
		return HookStateWaiting
	}
	return HookStateDone
}

// leftOverAttention reports whether a session is marked as waiting for a permission or an answer with no request open. The daemon marks it together with the request and has nobody to hand an answer to without one, so the mark is left over. An app can have the mark before the request, which is why SessionNeedsInput counts it.
func leftOverAttention(a SessionSnapshot) bool {
	return len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0
}

// goesOnWithNeeds reports whether a session between turns works on although it said that it needs something: its subagents work, it waits for what starts its next turn, or a command that it left running does. That one may be a development server, which never ends, so it does not count for a session that is blocked, that ended its reply with the question, or that asks for something routine, which is answered at once. With a code to confirm elsewhere the command is the sign-in that waits for it, and goes on by itself.
func goesOnWithNeeds(a SessionSnapshot) bool {
	if SessionWorking(a) {
		return true
	}
	p := a.Progress
	if p.PendingCode() != "" {
		return hasRunningCommand(a)
	}
	if p.Phase == PhaseBlocked || p.ReportedAt == nil || slices.ContainsFunc(p.Needs, func(n SessionNeed) bool { return n.Routine || n.Since.After(*p.ReportedAt) }) {
		return false
	}
	return hasRunningCommand(a)
}

// hasRunningCommand reports whether something that the session left running goes on. A heartbeat between two runs does not.
func hasRunningCommand(a SessionSnapshot) bool {
	return slices.ContainsFunc(a.BackgroundWork, func(w BackgroundWorkItem) bool { return !w.Idle })
}

// isStandingBotSession reports whether a is a bot's long-lived home or group session.
// Being idle with no messages yet is normal for a standing bot session and does not mean it waits for input.
func isStandingBotSession(a SessionSnapshot) bool {
	role := a.Labels["kaji.bot_role"]
	return role == "home" || role == "group"
}

// waitsForInput reports whether a session without a turn or a failure is not done: someone has to write to it, resume it or decide something first. Nothing has asked the user a question, which is SessionNeedsInput.
func waitsForInput(a SessionSnapshot) bool {
	if a.MoveProposal != nil || a.SkillProposal != nil || len(a.RuleProposals) > 0 {
		return true
	}
	if a.Status == SessionStatusClosed {
		return false
	}
	switch {
	case len(a.QueuedMessages) > 0:
		return true
	case a.LastSequence == 0:
		return !isStandingBotSession(a)
	case a.LastError != "":
		// The turn was cut off, as by a crash of the daemon.
		return true
	case a.Limits != nil && a.Limits.Stop != nil:
		return true
	}
	return a.Goal != nil && (a.Goal.Status == GoalPaused || a.Goal.Status == GoalBlocked || a.Goal.Status == GoalBudgetLimited)
}

// SessionStateFinished reports whether a session in this state has nothing left to do, so that it counts as active no more.
func SessionStateFinished(state string) bool {
	return state == HookStateDone || state == HookStateClosed || state == HookStateArchived
}

// SessionOver reports whether nothing goes on in the session any more, so that the daemon may put it away after a time: it is done or closed, or it failed and nothing brings it back. A failed session still counts as active, since somebody may want to look at it.
// A command that it left running does not hold it: a development server never ends, and would keep the session and its worktree for good. The time until the session is put away is what such a command has.
// For failed sessions, HookStateFailed hides Progress.Needs and recheck skips SessionStatusError (except sign-in errors, handled separately), so stale needs or proposals do not keep a failed session from finishing.
func SessionOver(a SessionSnapshot) bool {
	a.BackgroundWork = nil
	state := SessionHookState(a)
	if state != HookStateFailed {
		return SessionStateFinished(state)
	}
	return !SessionWorking(a) && len(a.LaterMessages) == 0
}

// SessionFinish says since when a session is done, closed or failed (SessionOver). It goes once the session has something to do again.
type SessionFinish struct {
	At time.Time `json:"at"`
	// Kept is why the daemon does not archive the session although its time has passed.
	Kept *SessionKept `json:"kept,omitempty"`
	// AutoArchived says that the daemon archived the session because it was finished, rather than someone.
	AutoArchived bool `json:"autoArchived,omitempty"`
	// MergedPR is the number of the merged pull request that proved the work to be done, on a session that was archived for it.
	MergedPR int `json:"mergedPr,omitempty"`
	// Restored says that someone took the session out of the archive and it has done nothing since. A merged pull request does not archive it again.
	Restored bool `json:"restored,omitempty"`
}

// ArchivedText says in plain words why the daemon archived the session, "" when it did not.
func (f *SessionFinish) ArchivedText() string {
	switch {
	case f == nil || !f.AutoArchived:
		return ""
	case f.MergedPR > 0:
		return fmt.Sprintf("pull request #%d is merged", f.MergedPR)
	}
	return "it was finished"
}

// SessionKept is the work of a finished session that would be easy to forget once the session is archived.
type SessionKept struct {
	// Cause is KeepUncommitted, KeepUnpushed, KeepOpenPR, KeepUnmerged or KeepGitUnknown.
	Cause WorkspaceCleanupKeepCause `json:"cause"`
	// Commits is set with KeepUnpushed, PullRequest with KeepOpenPR and Branch with KeepUnmerged.
	Commits     int    `json:"commits,omitempty"`
	PullRequest int    `json:"pullRequest,omitempty"`
	Branch      string `json:"branch,omitempty"`
}

// Text says in plain words what the session is kept for.
func (k SessionKept) Text() string {
	switch k.Cause {
	case KeepUncommitted:
		return "uncommitted changes"
	case KeepUnpushed:
		if k.Commits == 1 {
			return "1 commit on no remote"
		}
		return fmt.Sprintf("%d commits on no remote", k.Commits)
	case KeepOpenPR:
		return fmt.Sprintf("pull request #%d is open", k.PullRequest)
	case KeepUnmerged:
		return "branch " + k.Branch + " is not merged"
	case KeepGitUnknown:
		return "git could not be read"
	}
	return string(k.Cause)
}

// DefaultArchiveFinishedAfter applies while archive_finished_after is empty.
const DefaultArchiveFinishedAfter = 24 * time.Hour

// DefaultArchiveFailedAfter applies while archive_failed_after is empty.
const DefaultArchiveFailedAfter = 2 * time.Hour

// ArchiveFinishedDelay is how long a session stays done or closed before the daemon archives it, 0 for never.
func (c DaemonConfig) ArchiveFinishedDelay() (time.Duration, error) {
	switch raw := strings.ToLower(strings.TrimSpace(c.ArchiveFinishedAfter)); raw {
	case "":
		return DefaultArchiveFinishedAfter, nil
	case "off", "false", "0":
		return 0, nil
	default:
		d, err := ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("archive_finished_after: %w", err)
		}
		if d < 0 {
			return 0, errors.New("archive_finished_after must be a time such as 24h or 3d, or off")
		}
		return d, nil
	}
}

// ArchiveFailedDelay is how long a failed session stays before the daemon archives it, 0 for never.
// When archive_failed_after is empty it follows archive_finished_after: 0 when that is off, and otherwise the shorter of DefaultArchiveFailedAfter and archive_finished_after.
func (c DaemonConfig) ArchiveFailedDelay() (time.Duration, error) {
	switch raw := strings.ToLower(strings.TrimSpace(c.ArchiveFailedAfter)); raw {
	case "":
		finished, err := c.ArchiveFinishedDelay()
		if err != nil || finished == 0 {
			return 0, err
		}
		return min(DefaultArchiveFailedAfter, finished), nil
	case "off", "false", "0":
		return 0, nil
	default:
		d, err := ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("archive_failed_after: %w", err)
		}
		if d < 0 {
			return 0, errors.New("archive_failed_after must be a time such as 2h or 30m, or off")
		}
		return d, nil
	}
}

// SessionHookNeedsInputSince is since when a session in the state needs_input or blocked has waited; nil in the other states and when the time is not known.
func SessionHookNeedsInputSince(a SessionSnapshot) *time.Time {
	switch {
	case !StateAsks(SessionHookState(a)):
		return nil
	case SessionNeedsInput(a):
		return SessionNeedsInputSince(a)
	}
	return a.Progress.NeedsSince()
}

// EventWebhookConfig says where the daemon sends its events. An empty URL sends nothing.
type EventWebhookConfig struct {
	URL string `yaml:"url,omitempty"`
	// Secret signs each delivery as the generic-hmac webhook preset does; without one they are sent unsigned.
	Secret string `yaml:"secret,omitempty"`
	// Events limits the event types sent; empty sends all of them.
	Events []string `yaml:"events,omitempty"`
}

// Wants reports whether events of this type are sent.
func (c EventWebhookConfig) Wants(eventType string) bool {
	return c.URL != "" && (len(c.Events) == 0 || slices.Contains(c.Events, eventType))
}

// Validate rejects a URL the daemon cannot post to and event types it does not have. Its errors leave the URL out, which may hold a credential.
func (c EventWebhookConfig) Validate() error {
	if c.URL != "" {
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("event_webhook.url must be an http or https URL")
		}
	}
	for _, e := range c.Events {
		if !slices.Contains(EventWebhookTypes, e) {
			return fmt.Errorf("unknown event %q in event_webhook.events (expected %s)", e, strings.Join(EventWebhookTypes, ", "))
		}
	}
	return nil
}

// HookEvent is the JSON body of one delivery.
type HookEvent struct {
	// ID stays the same when a delivery is retried.
	ID   string    `json:"id"`
	Type string    `json:"type"`
	Time time.Time `json:"time"`
	// Severity is one of Severities. An older Kaji leaves it out.
	Severity string `json:"severity,omitempty"`
	// ServerID is the daemon the event is about.
	ServerID string `json:"serverId"`
	// HostName is that daemon's name. Only the control center sets it.
	HostName string `json:"hostName,omitempty"`
	// Stream names the run of numbers that Sequence and HostSequence belong to. It outlives restarts of the sending daemon and is another one only when that lost its numbers, which then start at 1 again. A sample of `kaji control test` has none and no numbers.
	Stream string `json:"stream,omitempty"`
	// Sequence counts the events of the stream, and HostSequence those of it that are about ServerID. A gap means that events were left out for their age (HookEventsBacklog) or lost, or could have been because the sending daemon was killed.
	Sequence     int64 `json:"sequence"`
	HostSequence int64 `json:"hostSequence,omitempty"`
	// Summary says the event in one plain line.
	Summary string `json:"summary"`
	// Session is set on every session event, and on the event of a pull request when the session it belongs to is known.
	Session *HookSession `json:"session,omitempty"`
	// Turn is set on session.started, session.finished and session.failed. A failure that the control center only learned from the state of a restarted host has none.
	Turn *HookTurn `json:"turn,omitempty"`
	// TaskKey is the task the session is registered for. Only the control center sets it.
	TaskKey string `json:"taskKey,omitempty"`
	// State is set on session.state, session.idle, session.progress, session.question and session.stuck, and PreviousState on the first two and on session.question; PreviousState is empty for a new session.
	State         string `json:"state,omitempty"`
	PreviousState string `json:"previousState,omitempty"`
	// NeedsInputSince is when the oldest open request was made. It is set with the states needs_input and blocked, and on session.question, session.stuck and session.resolved also with others.
	NeedsInputSince *time.Time `json:"needsInputSince,omitempty"`
	// Needs is what the session waits for, with the age of each. It is set with the states needs_input and blocked, on session.question and session.stuck, on session.permission_requested, which has that request alone, and on session.auto_answered, which has what was answered, and on session.resolved, which has all that was asked during the wait.
	Needs []ControlNeed `json:"needs,omitempty"`
	// Answer is what the session was told, on session.auto_answered.
	Answer string `json:"answer,omitempty"`
	// PreviousPhase is the phase before the one in Progress, on session.phase.
	PreviousPhase string `json:"previousPhase,omitempty"`
	// Progress is what the session last said about its work. It is set with State when the session said anything.
	Progress *SessionProgress `json:"progress,omitempty"`
	// Result is set with the state done, when the session said anything.
	Result *HookResult `json:"result,omitempty"`
	// Stuck says why a session is stuck. It is set on session.stuck.
	Stuck *ControlStuck `json:"stuck,omitempty"`
	// Cut is set on session.prompt_cut.
	Cut *HookPromptCut `json:"cut,omitempty"`
	// Host is set on host.pressure.
	Host *HookHost `json:"host,omitempty"`
	// GC is set on host.gc.
	GC *GCSummary `json:"gc,omitempty"`
	// Cleanup is set on worktree.cleanup.
	Cleanup *HookCleanup `json:"cleanup,omitempty"`
	// PullRequest is set on the pr events.
	PullRequest *HookPullRequest `json:"pullRequest,omitempty"`
	// Rollout is set on the rollout events and on release.published.
	Rollout *HookRollout `json:"rollout,omitempty"`
	// Budget is set on cloud.budget, beside Cloud, which names the provider.
	Budget *HookBudget `json:"budget,omitempty"`
	// Each of these is set on the events that start with its name; Provider is on host.provider_lost and host.provider_ready.
	Swarm     *HookSwarm     `json:"swarm,omitempty"`
	Placement *HookPlacement `json:"placement,omitempty"`
	Provider  *HookProvider  `json:"provider,omitempty"`
	Cloud     *HookCloud     `json:"cloud,omitempty"`
	Daemon    *HookDaemon    `json:"daemon,omitempty"`
	Auth      *HookAuth      `json:"auth,omitempty"`
	// Brain is set on brain.person.
	Brain *BrainCase `json:"brain,omitempty"`
	// Control is the control computer now. It is set on control.moved.
	Control *PlacementControl `json:"control,omitempty"`
	// Backlog is set on events.backlog.
	Backlog *HookBacklog `json:"backlog,omitempty"`
	// Test says that nothing happened: somebody asked for a sample with `kaji control test`.
	Test bool `json:"test,omitempty"`
	// Error says why a host is offline, when known, and why a session failed, on session.failed and with the states failed and waiting_reset of session.state.
	Error string `json:"error,omitempty"`
	// Digest is set on control.digest.
	Digest *ControlDigest `json:"digest,omitempty"`
}

// HookCleanup is what became of the worktree of a merged pull request.
type HookCleanup struct {
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title,omitempty"`
	Path        string `json:"path"`
	Branch      string `json:"branch,omitempty"`
	// PullRequest is the URL of the pull request.
	PullRequest string `json:"pullRequest,omitempty"`
	// Outcome is removed, kept or failed. Keep is the cause of kept, and Why says it, or the error, in plain words.
	Outcome WorkspaceCleanupOutcome   `json:"outcome"`
	Keep    WorkspaceCleanupKeepCause `json:"keep,omitempty"`
	Why     string                    `json:"why,omitempty"`
	// BranchKept is set when the branch stays although the worktree is gone.
	BranchKept string `json:"branchKept,omitempty"`
	FreedBytes int64  `json:"freedBytes,omitempty"`
}

// HookBudget is what the cloud nodes of a provider cost, in US dollars.
type HookBudget struct {
	SpentUSD  float64 `json:"spentUsd"`
	HourlyUSD float64 `json:"hourlyUsd"`
	DailyUSD  float64 `json:"dailyUsd"`
}

// HookResult is what came out of a session that is done.
type HookResult struct {
	// Summary is what the session reported when it was done, or else the beginning of its last reply.
	Summary string `json:"summary,omitempty"`
	// PullRequests are the URLs of the change requests that the session opened or reported.
	PullRequests []string `json:"pullRequests,omitempty"`
}

// HookSession identifies the session of an event. It carries no conversation text; what a session writes about its own work is in HookEvent.Progress and HookEvent.Result.
type HookSession struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	// ParentSessionID is the session that started this one as its worker.
	ParentSessionID string `json:"parentSessionId,omitempty"`
	// Dispatched says that the session was given its work by another session, a script, a board, a schedule or a control center (SessionDispatched).
	Dispatched bool   `json:"dispatched,omitempty"`
	Provider   string `json:"provider"`
	Model      string `json:"model,omitempty"`
	// Repository is the GitHub repository of the session's project as owner/name, and Branch what is checked out in its workspace.
	Repository string `json:"repository,omitempty"`
	Branch     string `json:"branch,omitempty"`
	// PullRequests are the URLs of the change requests the session opened.
	PullRequests []string `json:"pullRequests,omitempty"`
	// Kept is why a finished session is not archived yet.
	Kept *SessionKept `json:"kept,omitempty"`
}

// Outcomes of a turn.
const (
	HookTurnCompleted = "completed"
	HookTurnCanceled  = "canceled"
	HookTurnFailed    = "failed"
)

// HookTurn describes the turn of an event.
type HookTurn struct {
	ID string `json:"id"`
	// Outcome is empty while the turn runs.
	Outcome string `json:"outcome,omitempty"`
	Error   string `json:"error,omitempty"`
	// Continues says that more follows at once: a turn that a queued message or the session's goal starts, or a compaction of the context. A compaction has no events of its own. If nothing comes after it, its end reports the same turn once more, without Continues.
	Continues bool `json:"continues,omitempty"`
}

// PressureNone is the level of a host.pressure event once the shortage is over; the others are PressureWarning and PressureSevere.
const PressureNone = "none"

// HookHost is the machine's load.
type HookHost struct {
	Level string `json:"level"`
	// Pressure says what the machine is short of; nil at level none.
	Pressure *HostPressure `json:"pressure,omitempty"`
	Machine  MachineStatus `json:"machine"`
	// DiskUse is what takes the most space on the disk that is short, of what Kaji knows: workspaces, build caches and its own home, the largest first. Empty while the disk is not short.
	DiskUse []HookDiskUse `json:"diskUse,omitempty"`
}

// HookDiskUse is a directory that takes a lot of space.
type HookDiskUse struct {
	// Kind is DiskUseWorkspace, DiskUseCache or DiskUseHome.
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	// Partial says that the time was up before all of it was counted, so it is larger.
	Partial     bool   `json:"partial,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Title       string `json:"title,omitempty"`
}

// Kinds of HookDiskUse.
const (
	DiskUseWorkspace = "workspace" // the directory of a workspace
	DiskUseCache     = "cache"     // a build cache
	DiskUseHome      = "home"      // the Kaji home, with its daemon builds and rollouts
)

// HookRolloutNode says how a rollout went on one node.
type HookRolloutNode struct {
	Name string `json:"name"`
	// Outcome is rolled, current, skipped, waiting or failed.
	Outcome string `json:"outcome"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// WebhookDelivery tells how the deliveries to a webhook go.
type WebhookDelivery struct {
	// Waiting counts the events that are not delivered yet.
	Waiting int `json:"waiting"`
	// Latency is how long the last events took from when they happened until the receiver had them; nil before the first one since the daemon started.
	Latency *EventLatency `json:"latency,omitempty"`
	// DeliveredAt is when the receiver last accepted an event, nil before the first one since the daemon started.
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
	// Error says why the last attempt failed; empty once one succeeded. It leaves the URL out.
	Error string `json:"error,omitempty"`
}
