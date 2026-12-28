# Agent Note: A viewer reads the file that was checked

Status: implemented

## Problem

A session without `workspace.write`, such as that of a viewer, only reads registered workspaces and projects. `checkReadPaths` followed the links of a path and refused one that leads outside. The handler then opened the file by its name again. Whoever can write in the workspace, such as an agent, could put a link in the place of the file in between, and the viewer got the file behind it. With a file that changes all the time this works within seconds.

A project icon was read first and its path checked afterwards, with the same gap.

## Decision

- **The handler gets the file out of the registered folder that the check found, and that folder is held open** (`Daemon.readableTo`, `realpath.Inside`, on `os.Root`). A link that appears later cannot lead out of it. A link that stays in a registered folder works as before, also one from one registered folder into another.
- **The outermost registered folder is held**, because one that lies in another could itself be replaced by a link.
- It holds for everything that gives the content of a file: `file.read`, `file.version`, downloads and parts of them, `dir.sync.read`, `kiln.read_model` and `project.icon`.
- Sessions that can write read by the path as before (`realpath.Plain`). They can run a terminal on the computer.

## Alternatives considered

- **Check the path again after the read**: the link can be back in its place by then.
- **Refuse every link for a viewer**: worktrees share folders such as `node_modules` by links.

## Consequences

- Each such read opens the registered folder once more, and only for sessions that may not write.
- **Listings, watches and the text search still go by the path**: `file.list`, `file.subscribe` and the manifest of a sync can give the names, sizes and hashes behind such a link. `file.content_search` can give the lines that match, because it opens the files that it found by their path.
- **Requests that git answers stay as they are, which is a known limit.** Git takes the path of a folder and not a folder that is held open, and macOS has no way to hand one over. To mislead git, the folder of the workspace itself has to be replaced between the check and the start of git, not a file in it: git stores a link as a link and does not read what is behind it.

## Verification

`TestViewerReadsWhileALinkChanges` changes a file for a link to the outside and back while a viewer reads it in each of these ways, and first reads through a link that stays inside. It fails with the code before.
