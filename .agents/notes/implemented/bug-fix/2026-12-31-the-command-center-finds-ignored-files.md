# Agent Note: The command center finds ignored files

Status: implemented

## Problem

The command center found every file by its name, also one that Git ignores, by going through the folder for each query. It then took over the walk that the file search keeps, so that a file named like the query is among the 50 it gets. That walk leaves out what Git ignores, so `.env` could not be opened by its name any more. No note or commit wanted that.

## Decision

- The kept walk remembers the files that Git ignores one by one in folders it does not ignore, apart from the others. It reads the names of these folders anyway, so nothing more is asked of Git or the disk.
- Only the suggestions of the command center use them. The file search, "@" beyond the top folder ([its note](../feature/2026-12-27-at-finds-files-in-every-folder.md)) and the search in the contents of files leave them out as before.
- They come after the other files whose name matches and before those that only lie in a folder of that name, and at most 10 of them, so that the object files of a build do not take the places of the sources.
- Ignored folders are never gone through, nor are those that no search enters, such as `node_modules`.

## Alternatives considered

- **Go through the folder for each query again**: it is slow in large projects, and the first 50 hits were not the best ones.
- **Ignored files in the file search too**: "@" would offer secrets and build outputs to a session.
- **Every ignored file after all others**: a folder whose path has the query in it, with 50 files, would hide the file that was asked for.

## Consequences

Git reports a folder that holds nothing but ignored files as ignored itself, so what lies in it is not found.

## Verification

`TestSuggestionsHaveFilesThatGitIgnores` has ignored files in ignored and other folders, 200 object files beside two sources, a file made after the walk was kept, and a changed `.gitignore`.
