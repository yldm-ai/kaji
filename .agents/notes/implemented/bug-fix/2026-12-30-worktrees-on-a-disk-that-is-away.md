# Agent Note: Worktrees on a disk that is away stay worktrees

Status: implemented

## Problem

Before it added a worktree again, after it finished a removal that broke off, and when a restore failed, Kaji ran `git worktree prune` in the repository. That command drops the record of every worktree whose folder it cannot find. A worktree on an external disk that is not connected at that moment is one of them. Once the disk is back its files are there, but git answers "not a git repository" in it: its index, its HEAD and an unfinished merge or rebase are gone with the record.

## Decision

`ForgetWorktree` takes the path of the one worktree that Kaji works on and drops only its record, and only when no `.git` is there. A locked record stays, as with prune. Nothing in Kaji runs `git worktree prune`.

## Alternatives considered

- **`git worktree remove` for the one path**: it refuses a folder that exists without its `.git` file, which is what a removal that broke off can leave.
- **Lock worktrees on external disks**: it would need a rule for what an external disk is, and worktrees that users make themselves would still be lost.
- **`git worktree prune --expire`**: the age is that of the index in the record, so a worktree nobody touched for that long is still dropped.

## Consequences

Records of worktrees that the user deleted by hand stay until git's own `gc` drops them after three months, or until a worktree is added at the same path. Until then git counts their branches as checked out.

## Verification required

`TestWorktreesOnADiskThatIsAwayStay` and `TestForgetWorktree` in `packages/daemon/repo/git`.
