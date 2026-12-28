# Agent Note: Documents, folders and sessions with less to do

Status: implemented

## Problem

Three small things took a step for each item. A long PDF opened at its first page every time, also right after another file was looked at. A tree of files could be closed with one press but only be opened folder by folder. `kaji wait` and `kaji archive` took one session, so a script that started five of them had to write the loop and the error handling itself.

## Decision

- **A document opens where it was left.** The app keeps the page of the 200 documents read last, by host and full path, on the device. It covers every format the document viewer has pages for. A document left at its first page is not kept. The pages scrolled past go into one write.
- **"Expand folders by one level"** stands next to "Collapse folders" in the files. Each press opens every closed folder in view. It stops at 100 open folders.
- **`wait` and `archive` take several sessions.** `wait` watches all of them at once, prints one list and fails if one of them did not end with an answer, saying how many. `archive` checks all of them first: while one is running it archives none, unless `--force` is given. With one session the output and the exit code are the same as before.

## Alternatives considered

- **Opening the whole tree at once**: the daemon lists one folder at a time and a project can hold thousands, such as `node_modules`. Every open folder is read again on each refresh, which is also the reason for the limit.
- **The place in the document's viewer or on the daemon**: the viewer's module knows no storage, and where someone reads on the phone says nothing about the computer.
- **Archiving what can be archived**: a command that did half of its work is harder to repeat than one that did nothing.

## Consequences

- A document that got shorter opens at its last page. One that is renamed opens at its first.
- The place is a page, not a height within it.

## Verification

`TestDocumentPlaces` covers what is kept, the scenario `TestKajiMediaFiles` a PDF that is opened again, `TestKajiExplorerFolders` the folders, and the conversation test in `apps/cli` both commands against a daemon.
