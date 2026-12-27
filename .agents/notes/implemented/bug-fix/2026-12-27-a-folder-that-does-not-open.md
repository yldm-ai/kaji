# Agent Note: A folder that does not open does not hold a turn

Status: implemented

## Problem

macOS asks the user before a program may open Documents, Desktop, Downloads, iCloud Drive or another disk. The open does not return until somebody answers. On a Mac that is used from a phone nobody sees the question. A turn in such a project first waited for its checkpoint, before the message was even in the conversation, and then for an agent that hung in the same folder. Only the limit for quiet agents ended it, after 45 minutes by default and without the reason. A disk of the network that went away does the same on any system.

## Decision

- **The folder is read once off to the side** (`packages/daemon/internal/heldfolder`). Everybody who asks about a folder waits for the same read and only until their patience, counted from its beginning, is over. Whoever asks later knows at once. When the read returns, whatever it returned, the folder counts as usual again.
- **Git is not started in a folder that does not open** within five seconds. The checkpoint of the turn is left out, and the status of the checkout reports an error instead of keeping one of the shared places of the watcher.
- **A turn asks before its hooks and its agent start** and waits 15 seconds in all. Then it ends with its own error code, so that the app says in its own language to answer on the computer, and offers to send the message again. Stop ends the wait.
- **No list of guarded places.** The read costs a few hundredths of a millisecond and is kept for ten seconds, so every folder can be asked, on every system.

## Alternatives considered

- **Go on in a temporary folder**: the agent would answer about an empty folder as if it were the project.
- **Give the checkpoint a shorter limit**: the agent would still hang without a word, and a process that waits in the kernel may not end when it is told to.
- **Ask for the permission when a project is added**: it is asked then, but an update, a new Mac or a disk that is plugged in again brings the question back.

## Consequences

- A disk that needs more than five seconds to wake up costs that turn its checkpoint, and one that needs more than 15 ends the turn with the offer to try again.
- Each folder that never answers keeps one thread of the daemon until it does.
- Requests that only list or read files of such a project still wait; they hold up nobody else.

## Verification

`TestCheck` in `heldfolder`, `TestTurnInAFolderThatDoesNotOpen` in `session` (also a turn beside it, Stop, and a new try after the answer) and `TestHeldFolderRow` in the app. The question of macOS itself was not provoked: the tests make a folder wait.
