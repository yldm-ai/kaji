# Agent Note: Sessions that are over are reclaimed

Status: implemented

## Problem

A session whose turn failed stayed for good. `Finish` was only set for `done` and `closed`, so no job ever looked at a failed one, whatever `archive_finished_after` said. Done sessions stayed as well, because that setting was off unless somebody set it. Each of them kept its worktree on the disk, and a command it had left running went on. On a host that gets its work from elsewhere nobody opens these sessions to put them away.

## Decision

The daemon reclaims a session a day after it is over: it archives the session, ends what the session left running, and removes the worktree with the last session in it. `archive_finished_after` sets another time, and `off` or `0` switches it off.

- **`protocol.SessionOver` says what is over**: `done`, `closed`, and `failed` when nothing brings the session back. A usage limit that resets, a message for later, something it waits for, a stated need or an open proposal keep a failed session. `SessionStateFinished` is unchanged, so a failed session still counts as active and is reported as a failure until it is archived.
- **The default is 24 hours.** It was that before, and became opt-in because workspaces were emptied of conversations with no way back. That way exists now ([archived conversations come back](2026-12-27-archived-conversations-come-back.md)): Recent lists them, a message restores one, and a pinned workspace is left alone.
- **Work that is nowhere else still wins.** `sessionKept` and the rules of workspace cleanup decide, and neither is forced. A failed session with uncommitted changes, commits on no remote, an open pull request or an unmerged branch stays in the list and says why.
- **What a session left running ends, also when its work keeps it.** Background commands do not hold a session any more. Closing the provider session ends them. Programs that detached themselves end too, in the same pass.
- **Programs that detached themselves are found by their environment.** `resources.EndLeftBehind` ends those that work inside the worktree and carry the `KAJI_SESSION_ID` of one of its sessions. Both must match, so a terminal or an editor of the user in the same folder is never ended; it keeps the worktree instead, as before.
- **They go on only while somebody has a use for the worktree.** `leftProgramsEnd` decides it, next to `evaluateCleanup` and by the cause that keeps the worktree. It is the user who snoozed or pinned it, another workspace that shares it, or something that runs or is planned there. Work that is left in it is no such reason: uncommitted, unpushed or unmerged changes, local files, a nested repository, an open pull request, or Git that gives no answer. On a host that nobody looks at, a failed session with changes would otherwise leave its development server running for good.
- **The worktree is judged from the stored state** (`cleanupWSRuntime.finished`): no session is open and the one used last was archived automatically. Each pass looks again, so a restart between the archive and the removal, or a cause that passes, leaves nothing behind. When somebody archived the last session by hand, the worktree stays as it did.
- **A workspace that is taken back brings its last conversation along**, through `ArchivedSessionIDs`. Without an open session the next pass would remove it again.

## Alternatives considered

- **Treat `failed` as finished in `SessionStateFinished`**: one line. Failed sessions would vanish from the active counts, the digest and the inbox at the moment they fail, which is when somebody should see them.
- **Remove worktrees by force for failed sessions**: nothing would stay. What a failed session had not committed is often most of its work, and it cannot be brought back.
- **Reclaim at once, or after an hour as for a merge**: the disk is free sooner. A failure is often answered with "try again", and only a merge proves that nothing more comes.
- **Leave the default off and only include failed sessions**: nobody's setting changes. Then nothing is reclaimed on a host where nobody changes settings, which is the problem.
- **End every program that works in the worktree**: simpler than reading environments. It would close the editor or the shell of a person who looks at the result.
- **End the programs of archived sessions before the worktree is judged** (the first version of this decision): that ended them in a worktree that the user had snoozed since. It also never reached the detached programs of a session that its work keeps in the list, as that is not archived.
- **Let the programs go on in every worktree that stays**: one rule less. What keeps a worktree most often is work that nobody comes back for.
- **Archive the workspace and let garbage collection remove it**: no new rule. It waits another 7 days.

## Consequences

- On the first pass after the update, sessions that have been over for more than a day go together. `off` that was set before stays off.
- In a main checkout with changes every finished session is still kept, as Kaji does not know whose changes they are.
- A turn that was cut off by the end of the daemon is `waiting_input`, not `failed`, and stays.
- Where the system hides the environment of a process, as macOS does for some programs, one that detached itself goes on and keeps the worktree. The test of it runs on Linux only.
- A worktree that only ignored files keep has no session in the list any more. The workspace is still there, and the cleanup preview names the files.

Related: [finished sessions leave the list](2026-12-26-finished-sessions-leave-the-list.md) owns the states and what is left alone, [old waits are checked again](2026-12-29-old-waits-are-checked-again.md) the sessions with merged pull requests, [a merge removes the worktree](2026-12-27-a-merge-removes-the-worktree.md) the removal, and [failed sessions are reclaimed sooner with worktree snapshots](../bug-fix/2026-12-30-failed-sessions-reclaimed-with-snapshots.md) updates the policy for failed sessions and dirty worktrees.

## Verification

`TestSessionOver` in `packages/protocol` covers which failed sessions are over, `TestEndLeftBehind` in `packages/daemon/system/resources` which programs end. `TestOverSessionsAreReclaimed`, `TestLeftProgramsEndUnlessTheWorktreeIsWanted` and `TestReclaimCanBeSwitchedOff` in `packages/daemon/server` run the pass over real worktrees with failed and done sessions, unsaved changes, a session at work beside them, and a workspace that is taken back.
