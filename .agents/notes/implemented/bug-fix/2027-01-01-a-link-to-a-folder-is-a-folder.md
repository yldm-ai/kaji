# Agent Note: A link to a folder is a folder

Status: implemented

## Problem

A listing took the type of an entry from the directory, where a symbolic link is neither a file nor a folder. So the file tree and `kaji file ls` showed a link to a folder as a file, and pressing it answered "cannot read a directory". Kaji links shared folders into worktrees itself, so its own worktrees had such entries. A link to nothing looked like a file too.

## Decision

- **A listing and a search by name say where a link leads**, in the optional `FileEntry.link`: `followed`, `missing` or `refused`. A followed link to a folder has `isDir`, so older apps open it as well.
- **The target is looked up through the `Place` of whoever asks**, the one that also decides about reading a file behind the link. A session that may write follows every link. A viewer follows one that stays in the registered folders.
- **A viewer gets `refused` both for a target outside and for a link to nothing**, because the place refuses both alike. The difference would tell what exists outside.
- **Only a person goes through a link, one folder at a time.** The walks of searches and watchers are as they were and follow none, a folder merged into the row of its parent is never a link, and "Expand all" leaves links closed. A link that leads back up therefore costs one level for each press.
- Deleting, renaming and moving act on the link itself, as before.

## Alternatives considered

- **Set `isDir` alone, without a new field**: the row could not say that a link leads nowhere, `kaji file delete` could not tell a link from a folder that needs `--recursive`, and "Expand all" could go in a circle.
- **Resolve the path on the host and send the target**: it would tell a viewer about folders outside.
- **Leave out links that lead nowhere**: somebody who looks for the reason of a failed build needs to see them.

## Consequences

- A listing costs one more `stat` for each link, and nothing for other entries.
- An older command line with a newer daemon asks for `--recursive` before it deletes a link to a folder. It still deletes only the link.
- An older daemon does not say where links lead, so the apps show them as files, as before.

## Verification

- `TestAFolderBehindALinkIsAFolder` lists links to a folder, a file, nothing, themselves and the folder above, and searches beside them.
- `TestAFolderBehindALinkIsListedForWhoMayReadIt` compares what the owner and a viewer are told.
- `TestExplorerOpensALinkedFolder` and `TestPhoneOpensALinkedFolder` open one in the app.
