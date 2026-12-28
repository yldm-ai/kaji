# Agent Note: A viewer lists the folder that was checked

Status: implemented

## Problem

[Reads of a session without `workspace.write`](2026-12-28-a-viewer-reads-the-file-that-was-checked.md) come out of a folder that is held open. What goes through many files still took each by its path, after the check of the folder alone:

- `file.list` could give the names, sizes and times of a folder outside, when a link took the place of the folder that is listed or of one below it.
- The manifest of a sync could give the hashes and names of files outside.
- `file.content_search` opened what an earlier walk had found, and could give matching lines of a file outside.
- `file.subscribe` needed no race at all: when a link to the outside took the place of the watched file, the viewer was told the size and the hash of what is behind it, now and after every change.

## Decision

- **A listing, a manifest and a text search hold their folder open and reach everything from there** (`realpath.File.Folder`, an `os.Root`), for a session that may not write.
- **The version in an event of `file.subscribe` is read anew for such a session, by the same rules as `file.version`.** A file that it may not read any more gives an error.
- **A listing opens no folder behind a link that has just taken its place** (`O_NOFOLLOW`), for every session. The entry was a folder when it was read, so this changes nothing else.
- Sessions that can write go by the path as before, with the same calls to the system.

## Alternatives considered

- **Resolve and check every file of a search or manifest before it is opened**: this costs more than opening it from the held folder and leaves the gap.
- **End the watch when the file may not be read any more**: an editor that replaces files can put the right one back a moment later.

## Consequences

- **The names of files can still get out, which is a known limit.** `file.search` and the text search share one walk of the workspace between all sessions, and that walk goes by the path. When a link takes the place of a folder during the walk, `file.search` can name what lies behind it, but neither gives any content.
- An event for a file that a viewer watches reads that file once more.
- A manifest leaves out what a viewer may not reach and reports it as a read error, so a pull stops instead of taking part of the files.

## Verification

- `TestViewerListsWhileALinkChanges` changes a file and a folder for links to the outside and back while a viewer lists, searches and asks for manifests.
- `TestViewerWatchesOnlyWhatItMayRead` replaces a watched file by such a link and puts it back.
- Both fail with the code before.
