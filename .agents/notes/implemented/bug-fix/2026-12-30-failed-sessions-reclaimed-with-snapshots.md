# Agent Note: Failed sessions are reclaimed sooner with worktree snapshots

Status: implemented

## Problem

Failed sessions continued to stay in the active list and on the phone's `Failed` counter indefinitely, leaving their worktrees on disk:

1. **Dirty or unpushed failed worktrees stayed forever**: `archiveFinishedSessions` ran `sessionKept` on failed sessions identically to `done` sessions. Any failed session that edited files or committed locally before failing received `KeepUncommitted`, `KeepUnpushed`, or `KeepUnmerged` and never left `Failed`.
2. **24-hour delay and 10-minute startup delay**: failed sessions waited for `archive_finished_after` (24 hours), and `startSessionArchive` waited 10 minutes after daemon startup before its first pass, so frequent daemon rollouts kept resetting the timer.
3. **Stale `Progress.Needs` or proposals deadlocked failed sessions**: `protocol.SessionHookState` returns `HookStateFailed` for `SessionStatusError` (hiding `Progress.Needs`), `recheck` skips `SessionStatusError` (other than sign-in errors), and `protocol.SessionOver` returned `false` when `Progress.Needs` or proposals were present.
4. **Zero-sequence failed sessions skipped on startup backfill**: `session.Manager` only backfilled `Finish` on startup when `LastSequence > 0`, skipping sessions that failed before emitting any timeline entry.
5. **Ignored generated files blocked dispatched worktree cleanup**: under the default `keep_when: any_local_files`, gitignored build or generated files in dispatched worktrees blocked cleanup even after the session was archived.
6. **Remaining failed ledger gaps**: sessionless failed tasks (dispatch or placement failures with `SessionID == ""`), deadlocked sign-in failures (on archived workspaces or sessions where `ReadyForChecks` is false), one-shot failed bot `worker`/`look_around` sessions, stale workspace PR status or watches on already closed/merged PRs, and `refs/kaji/reclaimed/*` snapshots omitted from cloud salvage still left failed records stuck or risked losing reclaimed snapshots when a cloud node was destroyed.

## Decision

Failed sessions are reclaimed on a shorter schedule and their dirty worktrees are snapshotted into the main repository before removal, extending and partially superseding [sessions that are over are reclaimed](../feature/2026-12-29-over-sessions-are-reclaimed.md):

- **Separate failed reclaim delay (`archive_failed_after`)**: `DaemonConfig.ArchiveFailedDelay()` defaults to `DefaultArchiveFailedAfter` (2 hours), capped by `ArchiveFinishedDelay()` when shorter, and disabled (`0`) when `archive_finished_after` is `off` unless `archive_failed_after` is set explicitly. `done` and `closed` sessions keep the 24-hour default and all existing `sessionKept` protections.
- **Failed sessions leave `Failed` unless a PR is open or sign-in rechecks remain**: in `archiveFinishedSessions`, failed sessions are only held back for active use (`sessionsInUse`, pinned/snoozed workspace, non-archivable session), pending sign-in rechecks that can actually run (`(!known || !ws.Archived) && d.sessions.ReadyForChecks(a.ID) && session.SignInRecheckPending(a, recheckDelay)`), or open/draft pull requests (`watched` or `failedSessionOpenPR`, ignoring URLs that `SessionPRRefs` already records as `closed` or `merged`). Uncommitted, unpushed, or unmerged git state no longer keeps a failed session in the `Failed` list.
- **One-shot bot sessions reclaim while standing bot sessions stay**: `archivableSession` allows `kaji.bot_role` values `worker` and `look_around` to archive once finished or failed, while continuing to protect standing bot sessions (`home`, `group`, `incoming`, `project`, `studio`, and unroled legacy `kaji.bot_id` sessions).
- **Sessionless failed tasks auto-archive**: in `archiveFinishedSessions`, when `archive_failed_after > 0`, `taskLedger.archiveFailedTasks` archives this daemon's own sessionless `TaskFailed` records (`SessionID == ""`, `ContinuedOn == ""`, `MergedInto == ""`) once `archive_failed_after` has elapsed, preserving `Outcome: failed` and `Failure`. `taskLedger.follow` also preserves `Outcome: failed` for archived zero-sequence failed sessions.
- **Reclaimed snapshots survive cloud salvage**: `git.ReclaimedRefs` (`refs/kaji/reclaimed/`) is reported by `git.Service.UnsavedWork`, hashed in `SalvageState`, and bundled via `--glob=refs/kaji/reclaimed/*` in `SalvageBundle` so destroying a cloud node after reclaiming a dirty failed worktree preserves its snapshot.
- **Snapshot before worktree removal**: in `workspace_cleanup.go`, when removing a worktree whose last session failed and was auto-archived (`cleanupWSRuntime.failedFinished`), `pinReclaimedWorktreeSnapshot` records tracked modifications and untracked non-ignored files with `git.PinSnapshot` under `refs/kaji/reclaimed/<workspaceID>` in the main repository's shared git object database before running `git worktree remove --force`. Unmerged named branches stay intact in `refs/heads/<branch>` via `DeleteLandedBranch`. If `HiddenChanges` (`--skip-worktree`) exist or cannot be read, or if `PinSnapshot` fails, the worktree is kept (`KeepUncommitted`).
- **Taking a session back returns its work**: `recreateWorktree` puts the snapshot into the new worktree (`git.ReturnSnapshot`), deletions included, and then removes the ref. It does so only when the branch is still at the snapshot's parent, because older files on newer commits would undo them. Otherwise the ref stays and the daemon logs it. A ref that is still there when the workspace is reclaimed again gets a second name with its commit first (`git.KeepRef`), so no snapshot replaces another.
- **A session comes back with its workspace**: undoing its archiving, or a message to a session that the daemon archived, first runs `undoArchiveWorkspace` (`Daemon.returnWorkspace`). Before, only the session's flag changed, and the agent started in a folder that was gone. When the folder cannot be made again, the conversation comes back all the same.
- **Dispatched vs. interactive local files**: for dispatched failed worktrees (`protocol.SessionDispatched`), `KeepLocalFiles` is skipped so gitignored generated/build outputs do not strand automated worktrees. Interactive (non-dispatched) failed worktrees still enforce `KeepLocalFiles` (for example `.env`), archiving the session while keeping the worktree. `KeepNestedRepository` (including dirty submodules), `KeepOpenPR`, `KeepPinned`, `KeepPlanned`, `KeepSharedWorktree`, `KeepSessionRunning`, `KeepTerminalRunning`, `KeepSetupRunning`, `KeepScheduleRunning`, `KeepProcessRunning`, and `KeepGitUnknown` remain enforced for all workspaces.
- **No deadlock on stale needs/proposals and zero-sequence startup backfill**: `protocol.SessionOver` no longer blocks `HookStateFailed` on `Progress.Needs` or proposals; `session.Manager` startup backfill includes `SessionStatusError` even when `LastSequence == 0`.
- **Immediate startup archive pass**: `startSessionArchive` runs `archiveFinishedSessions` right after `reconcileStaleWaits` at daemon startup so overdue failed or done sessions are reclaimed promptly across restarts and upgrades.

## Alternatives considered

- **Force-delete failed worktrees without snapshotting**: simpler, but permanently loses uncommitted edits when a session fails partway through a change. Pinning `refs/kaji/reclaimed/<workspaceID>` preserves full recoverability in git while freeing the working tree directory and build artifacts.
- **Leave the snapshot for the user to find**: this was the first version. A session that was taken back, also by a message to it, went on in a worktree without its edits and nobody was told, and its next failure replaced the only ref that had them.
- **Keep `sessionKept` for failed sessions and only shorten the delay**: avoids snapshot code, but leaves every dirty or unpushed failed session stuck in `Failed` forever on worker hosts, which is the primary failure mode.
- **Skip `KeepLocalFiles` for all failed worktrees**: simpler than checking `SessionDispatched`, but risks deleting interactive users' gitignored `.env` or local credential files in a worktree where a session happened to fail.
- **Wait 10 minutes after startup before running `archiveFinishedSessions`**: keeps startup quiet, but hosts with frequent daemon rollouts never reclaim overdue failed sessions before the next restart.

## Consequences

- Overdue failed sessions drop out of the `Failed` counter on the phone, desktop, CLI, and control center within 2 hours of failing (and immediately on startup/upgrade for already-overdue sessions).
- Reclaimed dirty or detached failed worktrees remain recoverable from the main repository via `refs/kaji/reclaimed/<workspaceID>`, and unmerged branches remain in `refs/heads/<branch>`.
- What was staged comes back as an unstaged change, and a worktree on a detached HEAD does not get its files back by itself: they stay in the ref.
- `refs/kaji/reclaimed/*` refs of sessions that nobody takes back accumulate in the main repository's git refs until pruned manually or by a future ref-pruning rule, though they share the repository's object store and occupy far less disk than full worktrees with build artifacts.
- Interactive failed worktrees containing gitignored files or any worktree containing a dirty nested repository or `--skip-worktree` file remain on disk while their failed session is still archived out of `Failed`.

Related: partially supersedes [sessions that are over are reclaimed](../feature/2026-12-29-over-sessions-are-reclaimed.md); builds on [finished sessions leave the list](../feature/2026-12-26-finished-sessions-leave-the-list.md) and [ghost waiting_input reconciliation and phone display](2026-12-30-ghost-waiting-input-reconciliation-and-phone-display.md).

## Verification

- `packages/protocol`: `TestSessionOver`, `TestArchiveFailedDelay`.
- `packages/daemon/server`: `TestOverSessionsAreReclaimed`, `TestFailedSessionReclaimSnapshotsWorktreeAndPreservesBranch`, `TestReclaimedWorkComesBack`, `TestAReclaimedSessionComesBackWithItsWorktree`, `TestArchiveFailedAfterOffAndSignInRecheck`, `TestStartupBackfillsAndReclaimsZeroSequenceFailedSession`, `TestSessionlessFailedTasksAutoArchive`, `TestDeadlockedSignInAndEphemeralBotFailedSessionsReclaim`, `TestFailedSessionWithClosedOrMergedWatchedPRReclaims`, `TestCloudSalvagePreservesReclaimedSnapshots`, `TestArchiveFinishedAfterOverTheWire`, `TestEvaluateCleanupRules`.
- Live verification on the host daemon upgrading to the built binary and confirming an overdue dirty failed session (`se-9ee31ea7`) is archived (`failed` count drops to 0), its worktree is removed, and its uncommitted edits and unmerged branch are preserved in the main repository.
