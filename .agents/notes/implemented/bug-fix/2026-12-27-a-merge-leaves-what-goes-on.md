# Agent Note: A merge leaves what goes on in the worktree

Status: implemented

## Problem

Since [a merge removes the worktree](../feature/2026-12-27-a-merge-removes-the-worktree.md) by itself, the protections decide what a user finds again afterwards. A session counted as at work only during a turn. One whose subagents went on in the background, that waited for another session or that had messages left to send looked idle, so it was archived and its folder deleted. Schedules, waiting workflow runs and snoozed workspaces did not count at all. A second open pull request from the same branch did not either, nor did it matter whether a workspace was made or taken back only after the merge. When the forge did not name the merged commit, later commits went unnoticed.

## Decision

- **A session that continues by itself counts as at work** (`session_running`): running subagents, a wait for another session or a lock, queued messages, an active goal, a usage limit that it waits out. Commands that it left running count as programs in the folder (`process_running`). So does a session of another workspace that is at work in this worktree.
- **What is planned keeps the worktree** (`planned`): a message for later, a schedule that is not completed and runs in the folder or in one of its sessions, a workflow run that is not finished, a snoozed workspace. It is reported, as a recurring schedule does not end by itself.
- **An open pull request of the branch outweighs a merged one** with the same commit. Without an answer from the forge the last known one counts.
- **A merge from before the workspace was made does not count for it.** The forges tell the time (`mergedAt`).
- **A workspace that is taken back remembers its pull request**, also when it is not known to be merged, as nobody follows it while the workspace is archived. The mark goes once the pull request is seen open.
- **Without the merged commit the base branch has to have everything.**

These protections hold for every cleanup that runs by itself. A user who picks workspaces by hand is not held up by them, apart from running programs, which can be overridden as before.

## Alternatives considered

- **Archive the session and keep the folder**: the message, the goal and the subagents would still be lost.
- **Count every session that another one refers to**, as the archiving of finished sessions does: leads and workers of a swarm that ended long ago would keep their worktrees.
- **A time for when a workspace was taken back**: exact, but one more field in every record, and useless for forges that do not tell the time of a merge.
- **Let commands in the background go**: most are development servers. A test run or a deployment looks the same.

## Consequences

- The worktree of a merged pull request stays while a session has a development server running in it. The status says so.
- A schedule that was forgotten keeps its worktree until it is deleted.
- When schedules or workflow runs cannot be read, nothing is cleaned up.
- The daemon log names every cause once, also those that pass by themselves and are not worth an event.
- Older apps list such a worktree without the cause.

## Verification

`TestMergeLeavesWhatGoesOnThere`, `TestMergeLeavesABranchWithAnotherOpenPullRequest`, `TestMergeOfUnknownCommits`, `TestWorkspaceMadeAfterTheMergeStays` and `TestWorkspaceTakenBackStaysAfterTheMerge` merge into a real remote with a stand-in for `gh`. Each of them fails on the code before. `TestSessionsThatGoOnByThemselves` covers what counts as going on.
