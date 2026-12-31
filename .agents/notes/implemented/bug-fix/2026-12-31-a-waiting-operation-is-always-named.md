# Agent Note: A checkout names the operation that waits in it, with or without conflicts

Status: implemented

## Problem

The status of a checkout named a merge, rebase or cherry-pick only while files were in conflict. Resolving the last file ended the recovery card, although a rebase goes on only with `git rebase --continue`. The checkout then showed as "Detached HEAD" with nothing to push, a commit made in Kaji reported success, and the commits that the rebase had not replayed yet looked lost.

## Decision

`CheckoutStatus.Operation` is set whenever git's own state files are in the checkout's git directory, independent of `ConflictFiles`. The daemon reads them with a few `stat` calls in the directory that the cached layout already names, without a git process.

In the app `state.GitStopped` decides whether that operation needs more than a commit. A merge or a cherry-pick with resolved changes ends with a commit, so Commit stays the next step there. A rebase, and a cherry-pick with nothing to commit, keep the recovery card with the two git commands and the offer to give it to a session. `kaji checkout status` prints the operation in every case.

## Alternatives considered

- **Show the card for every operation**: a merge whose files are resolved needs only the commit that the button already offers, and the card would send it to a session.
- **Continue and Abort buttons**: they need a new daemon operation that runs hooks and editors, answers the next conflict and undoes a rebase safely. The commands in the card work today, and buttons can replace them later.

## Consequences

An older daemon names the operation only while there are conflicts, so an app connected to one shows what it did before.

## Verification required

`TestStatusNamesTheOperationUntilItEnds` in `packages/daemon/repo/git`, `TestGitStopped` in `apps/internal/state`, `TestCheckoutSaysWhereARepositoryStands` in `apps/cli` and the scenario `GitFailureRecovery`.
