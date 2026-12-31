# Agent Note: The merge, rebase or cherry-pick that waits in a checkout is ended from Kaji

Status: implemented

## Problem

A checkout names the operation that waits in it ([a waiting operation is always named](../bug-fix/2026-12-31-a-waiting-operation-is-always-named.md)), but the recovery card only printed the git commands that end it. On a phone and on another computer there is no terminal to type them in, and an agent had to know that `git rebase --continue` opens an editor and that a step without changes needs `--skip`.

## Decision

`checkout.operation.request` goes on with the operation or gives it up, `ServerFeatures.CheckoutOperation` announces it, and it needs the same permission as a commit. The card on computers and phones has Continue and Abort, and `kaji checkout continue` and `kaji checkout abort` do the same. Without the feature the card and `kaji checkout status` still name the git commands.

- **Continue** takes the message that git prepared: the editor of git is set to a command that does nothing. It is refused while files are in conflict, and while files of the step have changes that are not staged, because git leaves those out of a merge without a word. A commit that nothing is left of is skipped, and the answer names it. A new conflict comes back as `MERGE_CONFLICT` with its files, and a hook that stops the commit as `COMMIT_HOOK_FAILED` with its output, as for a commit.
- **Abort** asks first. It removes what belongs to the operation and keeps the rest: a merge or a cherry-pick is put back file by file, as a merge that Kaji itself could not finish is (`resetMerge`), and a rebase, whose own abort resets every file, first keeps the checkout under a ref when other files were edited since. The answer names the ref and the files.
- The request names the operation that the user saw. When that one is over, ended in a terminal for instance, nothing happens to the one that may wait there now, and the answer is `NO_OPERATION`.
- Requests for one checkout wait for each other, by its git directory, so linked worktrees do not hold each other up. Every request makes the daemon read and send the status again, also one that failed, because some commits may have been replayed.

The card shows every operation when the host can end it, also a merge that is resolved and would end with a plain commit, since Abort has no other place.

## Alternatives considered

- **Let the client send the git command through a terminal**: it needs no new request, but it hands the user the editor, the raw text of git and an exit code instead of the next conflict.
- **Always `--skip` when nothing is staged**: a rebase that waits at a step marked for editing, or after a commit made by hand, has nothing staged either, and `--skip` would drop that step.
- **`git merge --abort` alone**: it stops at a file that was staged before the merge and edited since, and it throws away edits in files that the merge changed.
- **A lock around every change of a checkout**: the other changes rely on the lock of the index and are tried again when it is taken. One around all of them would make a commit wait for a push hook, and it is a decision about all of them.

## Consequences

`git rebase --continue` runs prepare-commit-msg but neither pre-commit nor commit-msg, so these do not check a commit that a rebase replays. That is how git does it in a terminal too.

A git before 2.38 has no `merge-tree --write-tree`, and one before 2.40 none for the parent of a pick. Everything staged then counts as edited, so an abort keeps more under its ref than it needs to.

A revert, `git am` and a bisect are still named only as something that git itself has to end.

## Verification required

`operation_test.go` in `packages/daemon/repo/git`, `TestOperate` in `apps/internal/state`, `TestPhoneEndsAnOperation` in `apps/internal/ui/phone/thread`, `TestCheckoutContinueAndAbort` in `apps/cli` and the scenario `GitFailureRecovery`.
