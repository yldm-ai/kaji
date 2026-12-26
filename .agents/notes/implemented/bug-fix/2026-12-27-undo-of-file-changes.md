# Agent Note: Undo of a deletion, and moves that replace nothing

Status: implemented

## Problem

After two deletions in the file tree, Undo on the first message did nothing. Deleting a file closed its tab, and text typed there and not saved did not come back with the file. When the trash was emptied and got another file of the same name, Undo put that one back. A move or rename looked first whether the new name is free and then renamed, so a file that came there in between, from an agent or a second window, was replaced.

## Decision

- Undo on a message takes back the deletion that the message is about.
- The unsaved tabs that a deletion closes are kept with it and open again on Undo.
- An entry in the trash is known by its identity on the disk, not only by its name.
- Moves inside a workspace and into and out of the trash use the rename of the system that refuses to replace: `renamex_np` on macOS, `renameat2` on Linux, `MoveFileEx` without its replace flag on Windows. Where the system or the file system has none, the old check stays.

## Alternatives considered

- **A lock in the daemon around moves**: it does not hold back agents and other programs.
- **A hard link and then a removal**: it works for files only, and not on every file system.

## Consequences

No visible change besides Undo doing what it says.

## Verification required

`TestUndoOfAnEarlierDeletion`, `TestUndoOfADeletionBringsBackWhatWasTyped`, `TestRenameTogetherReplacesNothing`, `TestRestoreLeavesTheEntryOfAnotherAlone`, `TestNoReplace`.
