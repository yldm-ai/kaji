# Agent Note: The cleaning by itself keeps what it could lose

Status: implemented

## Problem

Kaji removes worktrees of archived workspaces by itself. It judged a worktree by `git status`, which does not show changes in files marked with `git update-index --assume-unchanged` or `--skip-worktree`. It did not look for programs that run there, found another workspace in the worktree only when both name the very same folder, acted on a list that can be minutes old, and deleted the branch of a workspace whenever it could, also with commits that are in no other branch. In the folder for temporary files it took every name that begins with `kaji-`.

## Decision

- Changes that git was told not to show count as unsaved work, for the cleaning and for a removal by hand.
- A worktree that is a clone of its own answers for its stashes and all of its branches.
- Right before a worktree is removed, the workspace and its surroundings are read again, and it stays when another workspace uses it, a folder in it or a link to it, or when a program that is not Kaji's own works in it. A shell that waits for input does not count.
- The branch goes only when its commit is in the default branch, the base or the branch that is checked out in the main folder, or when a merged pull request has it.
- Only names that end like those Go gives to temporary folders are taken as Kaji's own.

## Alternatives considered

- **Move worktrees to the trash**: they are often gigabytes, and the disk would not get freer, which is what the cleaning is for.
- **Keep every branch**: branches of merged work pile up, and the user asked for them to go.
- **Ask before each removal**: the cleaning exists so that nobody has to look after it. When in doubt it keeps the worktree and names the reason in Settings.

## Consequences

A worktree with a dev server that was forgotten stays until the server ends; `kaji gc` and the storage page say so, and removing it by force is still possible. On systems where Kaji cannot list the programs of a folder, that check says nothing.

## Verification required

`TestCleanupKeeps...` in `packages/daemon/server`, `TestRemoveWorktreeKeepsChangesGitSkips`, `TestNestedRepositoriesCountACloneItself`, `TestDeleteLandedBranch...` in `packages/daemon/repo/git` and the temporary folders in `packages/daemon/system/gc`.
