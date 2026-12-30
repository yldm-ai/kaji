//go:build !js

package server

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// cleanupGrace keeps a workspace touched this recently, which may still be in use (Orca WORKSPACE_CLEANUP_RULE_GRACE_MS).
const cleanupGrace = time.Hour

// cleanupInput is everything the cleanup rules read about one workspace, gathered by cleanupEvidence.
type cleanupInput struct {
	ws protocol.Workspace
	// mainCheckout is true when the workspace directory is its project's own checkout.
	mainCheckout    bool
	lastActivity    time.Time
	sessionRunning  bool
	terminalRunning bool
	setupRunning    bool
	// goesOn is true when a session there is between two turns and continues by itself.
	goesOn bool
	// planned is true when something is to happen there later.
	planned bool
	// shared is true when another active workspace uses the same directory.
	shared bool
	// scheduleRun is the status of the schedule run that created the workspace, empty when no run did.
	scheduleRun   string
	arenaFinished bool
	// finished is true when the last session there was archived because it was over (archive_finished_after or archive_failed_after).
	finished bool
	// failedFinished is true when finished is because the last session failed and was auto-archived.
	failedFinished bool
	// failedDispatched is true when failedFinished is for a dispatched session (automated worktree, not interactive user workspace).
	failedDispatched bool
	// detachedHead is true when the worktree has no branch checked out.
	detachedHead bool
	// failedSnapshotReady is true when failedFinished is set and the worktree has no hidden changes that git.PinSnapshot cannot preserve.
	failedSnapshotReady bool
	// swarmTaken is true when only swarm workers that are done worked here and their lead has the work.
	swarmTaken bool
	git        protocol.WorkspaceCleanupGit
	// unlanded is true when HEAD has commits that its merged pull request does not have and the base branch neither.
	unlanded bool
	// localFiles is nil until the gitignored files were checked.
	localFiles *protocol.AtRiskLocalFiles
	// nested is nil until the worktree was searched for other repositories.
	nested *protocol.NestedRepositories
	// processRunning is true when a program works in the worktree that Kaji did not start or that a session left running, or when that could not be found out.
	processRunning bool
}

// cleanupMode distinguishes the rule runner from a user who picked workspaces by hand; force is the user's "delete anyway".
type cleanupMode struct {
	manual bool
	force  bool
	// merged is the moment a pull request turned out to be merged: the work that just ended there is what the rule waits for, so it does not count as recent activity.
	merged bool
	// gc is garbage collection: of the rules only the merged one counts, and the worktrees of workspaces that were archived archivedDays ago go as well, 0 for none.
	gc           bool
	archivedDays int
	// lowDisk is garbage collection on a disk that is short of space, where an archived workspace only waits for cleanupGrace.
	lowDisk bool
	// programs asks for leftProgramsEnd and not for the worktree: the sessions there count as over, also when their work keeps them in the list, and whether another workspace uses the folder is found out in any case.
	programs bool
	// now is the time the run goes by, zero for the present.
	now time.Time
}

func (m cleanupMode) time() time.Time {
	if m.now.IsZero() {
		return time.Now().UTC()
	}
	return m.now
}

type cleanupVerdict struct {
	action   protocol.WorkspaceCleanupAction
	reason   protocol.WorkspaceCleanupReason
	keep     protocol.WorkspaceCleanupKeepCause
	daysLeft int
}

// evaluateCleanup is the one decision every cleanup entry point shares (Orca evaluateWorkspaceCleanup): which rule matches, then the first protection that keeps the workspace. Hand-picked workspaces skip the rule and policy checks, and force lifts only the protections of local work and of programs in the folder.
func evaluateCleanup(in cleanupInput, rules protocol.WorkspaceCleanupRules, source protocol.WorkspaceCleanupPolicySource, now time.Time, mode cleanupMode) cleanupVerdict {
	if in.ws.Kind != protocol.WorkspaceKindWorktree || in.mainCheckout {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepNotRemovable}
	}
	if !mode.manual {
		switch {
		case source == protocol.CleanupPolicyProjectOff:
			return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepProjectOff}
		case !mode.gc && !rules.AnyEnabled() && !in.finished:
			return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepRulesOff}
		case in.ws.Pinned:
			return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepPinned}
		}
	}
	v := matchCleanupRule(in, rules, now)
	if mode.gc {
		v = matchGC(in, rules, mode, now)
	}
	if v.action == protocol.CleanupKeep {
		if !mode.manual {
			return v
		}
		v = cleanupVerdict{action: protocol.CleanupDelete, reason: protocol.CleanupReasonManual}
	}
	keep := func(cause protocol.WorkspaceCleanupKeepCause) cleanupVerdict {
		return cleanupVerdict{action: protocol.CleanupKeep, reason: v.reason, keep: cause}
	}
	recent := !mode.manual && !mode.merged && now.Sub(in.lastActivity) < cleanupGrace
	if recent && v.reason != protocol.CleanupReasonMerged {
		return keep(protocol.KeepRecentlyActive)
	}
	switch {
	case in.sessionRunning:
		return keep(protocol.KeepSessionRunning)
	case !mode.manual && in.goesOn:
		return keep(protocol.KeepSessionRunning)
	case !mode.manual && in.planned:
		return keep(protocol.KeepPlanned)
	case in.terminalRunning:
		return keep(protocol.KeepTerminalRunning)
	case in.setupRunning:
		return keep(protocol.KeepSetupRunning)
	case in.scheduleRun == protocol.ScheduleRunRunning:
		return keep(protocol.KeepScheduleRunning)
	case !mode.manual && (in.git.PRState == "open" || in.git.PRState == "draft"):
		return keep(protocol.KeepOpenPR)
	}
	if v.action == protocol.CleanupArchive {
		return v
	}
	if in.shared {
		return keep(protocol.KeepSharedWorktree)
	}
	if mode.force {
		return v
	}
	keepWhen := rules.EffectiveKeepWhen()
	switch {
	case !in.git.Checked:
		return keep(protocol.KeepGitUnknown)
	case in.git.Dirty && !in.failedSnapshotReady:
		return keep(protocol.KeepUncommitted)
	case in.nested != nil && in.nested.Risky():
		// The commits of the worktree's own branch stay in the main repository. Those of a repository inside it do not, so no level lets it go.
		return keep(protocol.KeepNestedRepository)
	case keepWhen != protocol.KeepWhenUncommitted && in.git.Unpushed > 0 && v.reason != protocol.CleanupReasonSwarmWorker && !(in.failedFinished && (!in.detachedHead || in.failedSnapshotReady)):
		// A lead often merges its workers before it pushes, so the swarm rule does not wait for the push. It only matches when the lead's branch or the default branch contains these commits, and the deletion keeps the worker's own branch unless git finds it merged, so no commit becomes unreachable.
		// A reclaimed failed worktree also preserves its unmerged branch in the main repository (and pins a snapshot ref when detached or dirty).
		return keep(protocol.KeepUnpushed)
	case v.reason == protocol.CleanupReasonMerged && in.unlanded:
		return keep(protocol.KeepUnmerged)
	case keepWhen == protocol.KeepWhenAnyLocalFiles && !in.failedDispatched && in.localFiles != nil && in.localFiles.Risky():
		return keep(protocol.KeepLocalFiles)
	case in.processRunning:
		return keep(protocol.KeepProcessRunning)
	case recent:
		// After a merge the work that keeps the worktree is reported, and it matters more than the hour.
		return keep(protocol.KeepRecentlyActive)
	}
	return v
}

// leftProgramsEnd reports whether the programs end that sessions left running which are over. They do when the worktree can go, and also when only the work in it keeps it, as nobody may ever come back for that. They go on while somebody still has a use for the worktree, such as a user who snoozed it or another workspace.
func leftProgramsEnd(in cleanupInput, v cleanupVerdict) bool {
	if in.shared {
		return false
	}
	switch v.keep {
	case "", protocol.KeepProcessRunning,
		protocol.KeepUncommitted, protocol.KeepUnpushed, protocol.KeepUnmerged, protocol.KeepLocalFiles, protocol.KeepNestedRepository, protocol.KeepOpenPR, protocol.KeepGitUnknown:
		return true
	}
	return false
}

// matchCleanupRule returns the first rule that matches, in the order merged, finished schedule run, finished arena lane, finished swarm worker, finished sessions, inactivity; without a match it says why: waiting for the inactivity rule, already archived, or no rule.
func matchCleanupRule(in cleanupInput, rules protocol.WorkspaceCleanupRules, now time.Time) cleanupVerdict {
	del := func(reason protocol.WorkspaceCleanupReason) cleanupVerdict {
		return cleanupVerdict{action: protocol.CleanupDelete, reason: reason}
	}
	switch {
	case rules.Merged && mergedMatches(in):
		return del(protocol.CleanupReasonMerged)
	case rules.FinishedScheduleRuns && in.scheduleRun != "" && in.scheduleRun != protocol.ScheduleRunRunning:
		return del(protocol.CleanupReasonScheduleRun)
	case rules.FinishedArenaLanes && in.arenaFinished:
		return del(protocol.CleanupReasonArenaLane)
	case rules.FinishedSwarmWorkers && in.swarmTaken:
		return del(protocol.CleanupReasonSwarmWorker)
	case in.finished:
		return del(protocol.CleanupReasonFinished)
	}
	none := cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepNoRule}
	if rules.Inactive.Days <= 0 {
		return none
	}
	if left := idleDaysLeft(in, rules.Inactive.Days, now); left > 0 {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepWaiting, daysLeft: left}
	}
	action := rules.InactiveAction()
	if action == protocol.CleanupArchive && in.ws.Archived {
		return cleanupVerdict{action: protocol.CleanupKeep, reason: protocol.CleanupReasonInactive, keep: protocol.KeepAlreadyArchived}
	}
	return cleanupVerdict{action: action, reason: protocol.CleanupReasonInactive}
}

// mergedMatches reports whether the pull request of the workspace was merged. A workspace that the user brought back after that stays, and so does one that was made after it, to look at what was merged or because the branch got a second life.
func mergedMatches(in cleanupInput) bool {
	if in.git.PRState != "merged" {
		return false
	}
	if in.ws.Archived {
		return true
	}
	pr := cleanupStoredPR(in.ws)
	before := pr != nil && pr.MergedAt != nil && pr.MergedAt.Before(in.ws.CreatedAt)
	return !before && (in.ws.AutoArchivedPRURL == "" || in.ws.AutoArchivedPRURL != in.git.PRURL)
}

// matchGC is the rule of garbage collection: the pull request was merged, or the workspace was archived days ago. A low disk does not wait for these days: every protection of the work in the worktree applies all the same, and the branch stays unless its work landed.
func matchGC(in cleanupInput, rules protocol.WorkspaceCleanupRules, mode cleanupMode, now time.Time) cleanupVerdict {
	if rules.Merged && mergedMatches(in) {
		return cleanupVerdict{action: protocol.CleanupDelete, reason: protocol.CleanupReasonMerged}
	}
	if !in.ws.Archived || mode.archivedDays == 0 {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepNoRule}
	}
	if left := idleDaysLeft(in, mode.archivedDays, now); left > 0 && !mode.lowDisk {
		return cleanupVerdict{action: protocol.CleanupKeep, keep: protocol.KeepWaiting, daysLeft: left}
	}
	return cleanupVerdict{action: protocol.CleanupDelete, reason: protocol.CleanupReasonArchived}
}

// idleDaysLeft is how many days are left until nothing happened in the workspace for days, 0 when that is so.
func idleDaysLeft(in cleanupInput, days int, now time.Time) int {
	left := time.Duration(days)*24*time.Hour - now.Sub(in.lastActivity)
	if left <= 0 {
		return 0
	}
	return int((left + 24*time.Hour - 1) / (24 * time.Hour))
}
