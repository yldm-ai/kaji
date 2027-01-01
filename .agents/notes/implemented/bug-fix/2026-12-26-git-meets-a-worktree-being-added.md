# Agent Note: Git gives up when it meets a worktree that is being added

Status: implemented

## Problem

Before git creates or deletes a branch or a worktree, it reads the records of all worktrees of the repository. While another git adds one, the `commondir` file of its record is empty for a moment, and git then ends with `fatal: failed to read .../commondir`. Sessions that start together add their worktrees at the same moment, so one of them could fail. In a swarm, one such failure on the only computer that could do the work also failed the tasks that were still waiting.

A worktree that is being added can also lose its record. Until git has written the `locked` file, the record looks like that of a worktree whose folder was deleted, and `git worktree prune` removes it. Since Git 2.54 every commit may start a prune in the background, as the default strategy of `git maintenance run --auto` has one. So an agent that commits can make the creation of another session's worktree fail.

## Decision

- **A half-written record is a reason to wait.** `halfWrittenWorktree` recognizes the message, and `runGit` repeats the command as it does for a taken `index.lock`: up to six times within about 1.5 seconds.
- **`git worktree add` cleans up before it is repeated**, because git may have created the branch or the folder by then. A branch that the caller made before the command stays until the last attempt has failed.
- **A record that was pruned is a reason to add the worktree again** (`prunedWorktree`), with the same clean-up and the same limit. Only `addWorktree` asks for it, because one of the five messages also comes from a worktree that is broken for good.

## Alternatives considered

- **One lock for each repository**: no retry. The lock would be held during the whole checkout, which takes minutes in a large repository, and it does not stop a git that the user or an agent runs.
- **Repeat the task in the swarm**: a session or a card that starts by itself would still fail.
- **Turn the maintenance off in the repositories of the user**: no retry for a pruned record. It changes the configuration of a repository that is not Kaji's, and a prune that somebody runs by hand still gets in the way.

## Consequences

- A record that stays broken, for example after a full disk, makes creating a worktree fail a few seconds later than before, with git's own message. Newer versions of git have created the branch by then, and it stays, because no git can delete it until the record is repaired. The error says that something was left.
- The message is recognized by its text, like the other failures of git.

## Verification

`TestWorktreeAddWaitsForAnotherOneBeingWritten` empties the file and fills it again after 250 ms. It covers a new branch, a branch made earlier, the deletion of a branch and a record that stays broken.

`TestWorktreeAddWaitsForAPrune` gives each of the five messages once. They were collected with Git 2.56.1: with `git worktree prune` in a loop beside it, 92 of 1503 `git worktree add` failed, and each left its new branch behind.
