# Agent Note: Going back to a message keeps the files it writes over

Status: implemented

## Problem

Going back to a message with its files writes the checkpoint of that time over the files, also over what the user or another session changed since. The question before it says so, but no copy was kept. Git deletes a folder that stands where the checkpoint has a file, with ignored files and repositories in it. A file marked with `git update-index --assume-unchanged` was not in the checkpoint as it was, so that going back put the committed one in its place. When the files could not go back, the session of the agent had already gone back.

## Decision

- Before it writes, Kaji pins the files as they are as a commit under the session's checkpoints, with the ignored files that would be replaced. The session names the last 20 of these commits, the message in the app offers Undo files, and `kaji session rewind <id> --undo` does the same at any time later. Several rewinds are taken back one after the other. Undoing keeps such a commit too, but nothing in Kaji offers it.
- When a folder cannot be kept, because it has a repository of its own or more than 1000 ignored files or 100 MB of them, nothing is written and the message names it.
- When going back stops half way, the files are put back as they were.
- The files go back before the conversation.
- Checkpoints look at files marked as unchanged. The user's mark stays.

## Alternatives considered

- **Restore only files that the session changed**: Kaji cannot tell with certainty who changed a file, and a user who goes back wants the state of that time.
- **`git stash`**: the stash belongs to the user and is shared by all worktrees.
- **Delete the files on Undo that going back brought back**: they stay, as going back also leaves newer files in place.

## Consequences

Each rewind of files keeps one more commit until the session is deleted. An older daemon refuses the new mode, and an older app shows no Undo.

## Verification required

`TestRestoreKeeping...` and `TestCheckpointHoldsFilesMarkedUnchanged` in `packages/daemon/repo/git`, `TestRewindOfFilesCanBeTakenBack` and `TestRewindThatFailsOnTheFilesLeavesTheConversation` in `packages/daemon/agents/session`.
