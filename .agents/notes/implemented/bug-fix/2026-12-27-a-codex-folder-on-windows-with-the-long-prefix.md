# Agent Note: A Codex folder on Windows with the long prefix

Status: implemented

## Problem

The list of a folder's Codex sessions compares the folder that Codex wrote into the session file with the workspace's. On Windows that folder can have the prefix `\\?\`, which means the same folder but is another text, so the session would be missing from the list. Alma fixed the same for the folders in Codex's database.

## Decision

`ListProviderSessions` in `packages/daemon/agents/providers/codex.go` reads the folder without the prefix, also in its form for network shares (`\\?\UNC\server\share` is `\\server\share`). The session then also shows and imports with the plain folder.

## Alternatives considered

- **Compare through the file system**: a folder that is gone could not be compared, and its sessions can still be read.

## Consequences

- None on macOS and Linux, where no folder begins like this. Whether Codex writes the prefix into its session files, and not only into its database, was not checked on Windows.
